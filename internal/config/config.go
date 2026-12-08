package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"home-hub-cloud/internal/outbound"

	"golang.org/x/crypto/bcrypt"
)

const MaxRefreshMinutes = int64((1<<63 - 1) / time.Minute)

type Config struct {
	Addr          string
	DataDir       string
	MasterKey     string
	AdminHash     []byte
	DeviceToken   string
	IngestToken   string
	OutboundProxy string
	StaticDir     string
	DeviceTTL     time.Duration
	SSEHeartbeat  time.Duration
	AutoRefresh   time.Duration
}

func (c Config) DBPath() string { return filepath.Join(c.DataDir, "hub.db") }

func Load() (Config, error) { return load(os.Getenv) }

func LoadAddress() (string, error) { return listenAddress(os.Getenv) }

func load(env func(string) string) (Config, error) {
	addr, err := listenAddress(env)
	if err != nil {
		return Config{}, err
	}
	ttl, err := duration(env, "DEVICE_TTL_SECONDS", 75, time.Second)
	if err != nil {
		return Config{}, err
	}
	heartbeat, err := duration(env, "SSE_HEARTBEAT_SECONDS", 25, time.Second)
	if err != nil {
		return Config{}, err
	}
	refresh, err := duration(env, "AUTO_REFRESH_MINUTES", 15, time.Minute)
	if err != nil {
		return Config{}, err
	}
	master := env("HUB_MASTER_KEY")
	if strings.TrimSpace(master) == "" {
		return Config{}, errors.New("必须设置 HUB_MASTER_KEY，开发环境也需要持久化的加密主密钥")
	}
	hash := []byte(strings.TrimSpace(env("HUB_ADMIN_PASSWORD_HASH")))
	switch {
	case len(hash) > 0:
		if _, err := bcrypt.Cost(hash); err != nil {
			return Config{}, errors.New("HUB_ADMIN_PASSWORD_HASH 必须是有效的 bcrypt 哈希")
		}
	case env("HUB_ADMIN_PASSWORD") != "":
		hash, err = bcrypt.GenerateFromPassword([]byte(env("HUB_ADMIN_PASSWORD")), bcrypt.DefaultCost)
		if err != nil {
			return Config{}, errors.New("HUB_ADMIN_PASSWORD 无法进行 bcrypt 哈希")
		}
	}
	proxy := strings.TrimSpace(env("HUB_OUTBOUND_PROXY"))
	if proxy != "" {
		if _, err := outbound.ParseProxy(proxy); err != nil {
			return Config{}, errors.New("HUB_OUTBOUND_PROXY 无效")
		}
	}
	return Config{
		Addr: addr, DataDir: first(env("HUB_DATA_DIR"), "./data"), MasterKey: master, AdminHash: hash,
		DeviceToken:   first(env("HUB_DEVICE_TOKEN"), env("VIBE_VIEW_TOKEN"), env("VIBE_TOKEN")),
		IngestToken:   first(env("HUB_INGEST_TOKEN"), env("VIBE_INGEST_TOKEN"), env("VIBE_TOKEN")),
		OutboundProxy: proxy, StaticDir: strings.TrimSpace(env("HUB_STATIC_DIR")),
		DeviceTTL: ttl, SSEHeartbeat: heartbeat, AutoRefresh: refresh,
	}, nil
}

func listenAddress(env func(string) string) (string, error) {
	value := first(env("PORT"), env("ADDR"), "8080")
	host, port := "", value
	if strings.Contains(value, ":") {
		var err error
		host, port, err = net.SplitHostPort(value)
		if err != nil || strings.ContainsAny(host, " /@?#\\\t\r\n") {
			return "", errors.New("PORT 或 ADDR 必须是端口号或合法监听地址")
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return "", errors.New("监听端口必须在 1 到 65535 之间")
	}
	return net.JoinHostPort(host, strconv.FormatUint(number, 10)), nil
}

func duration(env func(string) string, key string, fallback int64, unit time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(env(key))
	if value == "" {
		return time.Duration(fallback) * unit, nil
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil || number <= 0 || number > int64((1<<63-1)/unit) {
		return 0, fmt.Errorf("%s 必须是有效的正整数", key)
	}
	return time.Duration(number) * unit, nil
}

func first(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

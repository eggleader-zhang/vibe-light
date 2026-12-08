package relay

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port         string
	IngestToken  string
	ViewToken    string
	DeviceTTL    time.Duration
	SSEHeartbeat time.Duration
}

func LoadConfig() (Config, error) {
	return loadConfig(os.Getenv)
}

func LoadPort() (string, error) {
	return parsePort(os.Getenv("PORT"))
}

func loadConfig(getenv func(string) string) (Config, error) {
	port, err := parsePort(getenv("PORT"))
	if err != nil {
		return Config{}, err
	}
	shared := strings.TrimSpace(getenv("VIBE_TOKEN"))
	ingest := strings.TrimSpace(getenv("VIBE_INGEST_TOKEN"))
	view := strings.TrimSpace(getenv("VIBE_VIEW_TOKEN"))
	if ingest == "" {
		ingest = shared
	}
	if view == "" {
		view = shared
	}
	if ingest == "" || view == "" {
		return Config{}, fmt.Errorf("请设置 VIBE_TOKEN，或同时设置 VIBE_INGEST_TOKEN 和 VIBE_VIEW_TOKEN")
	}
	ttl, err := seconds(getenv, "DEVICE_TTL_SECONDS", 75*time.Second)
	if err != nil {
		return Config{}, err
	}
	heartbeat, err := seconds(getenv, "SSE_HEARTBEAT_SECONDS", 25*time.Second)
	if err != nil {
		return Config{}, err
	}
	return Config{Port: port, IngestToken: ingest, ViewToken: view, DeviceTTL: ttl, SSEHeartbeat: heartbeat}, nil
}

func parsePort(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "8080", nil
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	if err != nil || port == 0 {
		return "", fmt.Errorf("PORT 必须是 1 到 65535 之间的整数")
	}
	return strconv.FormatUint(port, 10), nil
}

func seconds(getenv func(string) string, key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getenv(key))
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 || n > int64((1<<63-1)/time.Second) {
		return 0, fmt.Errorf("%s 必须是有效的正整数秒数", key)
	}
	return time.Duration(n) * time.Second, nil
}

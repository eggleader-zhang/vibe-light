package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"home-hub-cloud/internal/model"
)

// DefaultSocket 是 macOS 和 Linux 的默认端点。
const DefaultSocket = "/tmp/vibe-agent.sock"

type Config struct {
	RelayURL       string `json:"relayUrl"`
	Token          string `json:"token"`
	DeviceID       string `json:"deviceId"`
	DeviceName     string `json:"deviceName"`
	SocketPath     string `json:"socketPath"`
	DSHSessionsDir string `json:"dshSessionsDir"`
}

func DefaultConfig() Config {
	name, _ := os.Hostname()
	name = model.CleanText(name, model.MaxDeviceName)
	if name == "" {
		name = "dev-machine"
	}
	id := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return '-'
	}, strings.ToLower(name))
	id = strings.Trim(id, "-._")
	if id == "" {
		id = "dev-machine"
	}
	return Config{RelayURL: "http://127.0.0.1:8080", DeviceID: id, DeviceName: name, SocketPath: defaultSocketPath()}
}

// ConfigPath 返回配置路径和是否由用户显式指定。
func ConfigPath(explicit string) (string, bool, error) {
	if explicit == "" {
		explicit = os.Getenv("VIBE_CONFIG")
	}
	if explicit != "" {
		return explicit, true, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, fmt.Errorf("无法确定配置文件路径：%w", err)
	}
	return filepath.Join(home, ".config", "vibe-agent", "config.json"), false, nil
}

func LoadConfig(explicit string) (Config, error) {
	path, required, err := ConfigPath(explicit)
	if err != nil {
		return Config{}, err
	}
	return loadConfig(path, required, DefaultConfig(), os.LookupEnv)
}

func loadConfig(path string, required bool, config Config, lookup func(string) (string, bool)) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil && (required || !errors.Is(err, os.ErrNotExist)) {
		return Config{}, fmt.Errorf("读取配置文件失败：%w", err)
	}
	if err == nil {
		decoded := &config
		if err := json.Unmarshal(data, &decoded); err != nil || decoded == nil {
			return Config{}, fmt.Errorf("配置文件 %s 必须是合法的 JSON 对象", path)
		}
	}
	env := map[string]*string{
		"VIBE_RELAY_URL":        &config.RelayURL,
		"VIBE_TOKEN":            &config.Token,
		"VIBE_DEVICE_ID":        &config.DeviceID,
		"VIBE_DEVICE_NAME":      &config.DeviceName,
		"VIBE_SOCKET_PATH":      &config.SocketPath,
		"VIBE_DSH_SESSIONS_DIR": &config.DSHSessionsDir,
	}
	for key, destination := range env {
		if value, ok := lookup(key); ok {
			*destination = value
		}
	}
	return config, nil
}

func (c Config) dshSessionsDir() string {
	switch strings.ToLower(strings.TrimSpace(c.DSHSessionsDir)) {
	case "off", "disabled", "none":
		return ""
	case "":
		if home := os.Getenv("DSH_HOME"); home != "" {
			return filepath.Join(home, "sessions")
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, ".dsh", "sessions")
	default:
		return filepath.Clean(c.DSHSessionsDir)
	}
}

// ResolveSocket 返回查询和 Hook 使用的本机端点路径。
func ResolveSocket(configPath, override string) (string, error) {
	if override != "" {
		return absoluteSocket(override)
	}
	if path, ok := os.LookupEnv("VIBE_SOCKET_PATH"); ok {
		return absoluteSocket(path)
	}
	config, err := LoadConfig(configPath)
	if err != nil {
		return "", err
	}
	return absoluteSocket(config.SocketPath)
}

func absoluteSocket(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("本机端点路径不能为空")
	}
	return filepath.Abs(path)
}

func (c Config) reportURL() (string, error) {
	if !model.ValidDeviceID(c.DeviceID) {
		return "", fmt.Errorf("deviceId 必须是有效的 URL 路径段，长度最多 128 个字符")
	}
	base, err := url.Parse(strings.TrimSpace(c.RelayURL))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" ||
		base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		return "", fmt.Errorf("relayUrl 必须是无凭据、查询参数或片段的 HTTP(S) 基址")
	}
	return base.JoinPath("api", "v1", "devices", url.PathEscape(c.DeviceID), "report").String(), nil
}

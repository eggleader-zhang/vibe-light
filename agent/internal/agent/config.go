package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"home-hub-cloud/agent/internal/model"
)

// DefaultSocket 是 macOS 和 Linux 的默认端点。
const DefaultSocket = "/tmp/vibe-agent.sock"

type Config struct {
	RelayURL                string `json:"relayUrl"`
	Token                   string `json:"token"`
	DeviceID                string `json:"deviceId"`
	DeviceName              string `json:"deviceName"`
	SocketPath              string `json:"socketPath"`
	DSHSessionsDir          string `json:"dshSessionsDir"`
	AntigravityUsageEnabled *bool  `json:"antigravityUsageEnabled,omitempty"`
	AgyBinPath              string `json:"agyBinPath,omitempty"`
	AgyProxyURL             string `json:"agyProxyUrl,omitempty"`
}

// ConfigSummary 只列出可对外展示的配置，避免将含有令牌的 Config 直接输出。
type ConfigSummary struct {
	ConfigPath              string `json:"configPath"`
	RelayURL                string `json:"relayUrl"`
	HasToken                bool   `json:"hasToken"`
	DeviceID                string `json:"deviceId"`
	DeviceName              string `json:"deviceName"`
	SocketPath              string `json:"socketPath"`
	DSHSessionsDir          string `json:"dshSessionsDir"`
	AntigravityUsageEnabled *bool  `json:"antigravityUsageEnabled,omitempty"`
	AgyBinPath              string `json:"agyBinPath,omitempty"`
	AgyProxyURL             string `json:"agyProxyUrl,omitempty"`
}

func (c Config) summary(path string) ConfigSummary {
	return ConfigSummary{
		ConfigPath: c.publicText(path), RelayURL: c.publicText(c.RelayURL), HasToken: strings.TrimSpace(c.Token) != "",
		DeviceID: c.publicText(c.DeviceID), DeviceName: c.publicText(c.DeviceName),
		SocketPath: c.publicText(c.SocketPath), DSHSessionsDir: c.publicText(c.DSHSessionsDir),
		AntigravityUsageEnabled: c.AntigravityUsageEnabled,
		AgyBinPath:              c.publicText(c.AgyBinPath),
		AgyProxyURL:             c.publicText(strings.TrimSpace(c.AgyProxyURL)),
	}
}

// 代理摘要只展示协议和主机，解析失败时连同可能含有凭据的原文一起隐藏。
func publicProxyURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Hostname() == "" || u.User == nil && strings.Contains(raw, "@") {
		return "[已脱敏]"
	}
	if u.User != nil {
		return u.Scheme + "://***@" + u.Host
	}
	return u.Scheme + "://" + u.Host
}

// 错误提示也可能只包含凭据部分，或把转义的用户名和密码解码后展示。
func redactProxy(value, proxy string) string {
	if strings.Contains(value, proxy) {
		value = strings.ReplaceAll(value, proxy, publicProxyURL(proxy))
	}
	at := strings.LastIndexByte(proxy, '@')
	if at <= 0 {
		return value
	}
	info := proxy[:at]
	if _, rest, ok := strings.Cut(info, "://"); ok {
		info = rest
	}
	_, password, ok := strings.Cut(info, ":")
	if !ok || password == "" {
		return value
	}
	value = strings.ReplaceAll(value, info, "***")
	if decoded, err := url.PathUnescape(info); err == nil && decoded != info {
		value = strings.ReplaceAll(value, decoded, "***")
	}
	if decoded, err := url.PathUnescape(password); err == nil && decoded != password {
		value = redactToken(value, decoded)
	}
	return redactToken(value, password)
}

// 防止误粘贴到路径、设备名称或会话字段中的代理凭据和令牌被再次展示。
func (c Config) publicText(value string) string {
	if proxy := strings.TrimSpace(c.AgyProxyURL); proxy != "" && value != "" {
		value = redactProxy(value, proxy)
	}
	if strings.Contains(value, "@") {
		value = urlCredentials.ReplaceAllString(value, "${1}***@")
	}
	return redactToken(value, strings.TrimSpace(c.Token))
}

func redactToken(value, token string) string {
	if token == "" || !strings.Contains(value, token) {
		return value
	}
	if token == value {
		return "[已脱敏]"
	}
	// 单个字母也可能出现在协议名中，短令牌仅按完整词匹配。
	if shortToken.MatchString(token) {
		pattern := regexp.MustCompile(`\b` + regexp.QuoteMeta(token) + `\b`)
		return pattern.ReplaceAllString(value, "[已脱敏]")
	}
	return strings.ReplaceAll(value, token, "[已脱敏]")
}

var shortToken = regexp.MustCompile(`^[a-zA-Z0-9]{1,7}$`)
var urlCredentials = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/?#\s]*@`)

func (c Config) antigravityEnabled(installed bool) bool {
	if c.AntigravityUsageEnabled != nil {
		return *c.AntigravityUsageEnabled
	}
	return installed
}

func (c Config) antigravityDisabled() bool {
	return c.AntigravityUsageEnabled != nil && !*c.AntigravityUsageEnabled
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

func readConfigFile(path string, required bool, config *Config) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil && (required || !errors.Is(err, os.ErrNotExist)) {
		return nil, fmt.Errorf("读取配置文件失败：%w", err)
	}
	if err == nil && (json.Unmarshal(data, &config) != nil || config == nil) {
		return nil, fmt.Errorf("配置文件 %s 必须是合法的 JSON 对象", path)
	}
	return data, nil
}

func loadConfig(path string, required bool, config Config, lookup func(string) (string, bool)) (Config, error) {
	if _, err := readConfigFile(path, required, &config); err != nil {
		return Config{}, err
	}
	if lookup == nil {
		return config, nil
	}
	env := map[string]*string{
		"VIBE_RELAY_URL":        &config.RelayURL,
		"VIBE_TOKEN":            &config.Token,
		"VIBE_DEVICE_ID":        &config.DeviceID,
		"VIBE_DEVICE_NAME":      &config.DeviceName,
		"VIBE_SOCKET_PATH":      &config.SocketPath,
		"VIBE_DSH_SESSIONS_DIR": &config.DSHSessionsDir,
		"VIBE_AGY_BIN_PATH":     &config.AgyBinPath,
		"VIBE_AGY_PROXY_URL":    &config.AgyProxyURL,
	}
	for key, destination := range env {
		if value, ok := lookup(key); ok {
			*destination = value
		}
	}
	if value, ok := lookup("VIBE_ANTIGRAVITY_USAGE_ENABLED"); ok {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "auto":
			config.AntigravityUsageEnabled = nil
		case "true", "1":
			config.AntigravityUsageEnabled = new(true)
		case "false", "0":
			config.AntigravityUsageEnabled = new(false)
		default:
			return Config{}, fmt.Errorf("VIBE_ANTIGRAVITY_USAGE_ENABLED 必须为 true、false、1、0 或 auto")
		}
	}
	return config, nil
}

// NormalizeRelayURL 只接受中转服务基址。解析错误可能包含凭据，不能直接返回。
func NormalizeRelayURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	base, err := url.Parse(raw)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || !validRelayHost(base) {
		return "", fmt.Errorf("relayUrl 必须是包含有效主机名和可选端口的 HTTP 或 HTTPS 地址")
	}
	if base.User != nil || strings.ContainsAny(raw, "?#") {
		return "", fmt.Errorf("relayUrl 不能包含用户名、密码、查询参数或片段")
	}
	// 只处理路径末尾，保留反向代理前缀和路径中已转义的分隔符。
	path := strings.TrimRight(base.EscapedPath(), "/")
	const suffix = "/api/v1"
	for len(path) >= len(suffix) && strings.EqualFold(path[len(path)-len(suffix):], suffix) {
		path = strings.TrimRight(path[:len(path)-len(suffix)], "/")
	}
	base.Path, base.RawPath = "", ""
	return base.String() + path, nil
}

func validRelayHost(base *url.URL) bool {
	host := base.Hostname()
	if host == "" || strings.HasSuffix(base.Host, ":") {
		return false
	}
	if port := base.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return false
		}
	}
	if strings.HasPrefix(base.Host, "[") {
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.Is6()
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	if strings.Count(host, ".") == 3 && strings.Trim(host, "0123456789.") == "" {
		_, err := netip.ParseAddr(host)
		return err == nil
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) {
				return false
			}
		}
	}
	return true
}

func (c *Config) normalizeRelay() error {
	c.RelayURL = strings.TrimSpace(c.RelayURL)
	if c.RelayURL == "" {
		return nil
	}
	var err error
	c.RelayURL, err = NormalizeRelayURL(c.RelayURL)
	return err
}

// SaveConfig 原子替换完整配置，允许首次设置时暂不填写中转地址和令牌。
func SaveConfig(configPath string, cfg Config) error {
	path, _, err := ConfigPath(configPath)
	if err != nil {
		return err
	}
	return writeConfig(path, &cfg, nil)
}

func writeConfig(path string, cfg *Config, previous []byte) error {
	if err := cfg.normalizeRelay(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("无法编码代理配置")
	}
	// 增量保存时保留其他版本写入的扩展字段，避免大整数经过浮点转换。
	if previous != nil {
		var old, next map[string]json.RawMessage
		if json.Unmarshal(previous, &old) != nil || json.Unmarshal(data, &next) != nil {
			return fmt.Errorf("合并代理配置失败")
		}
		// 显式清空后这些字段会被省略，不能把磁盘上的旧值当作扩展字段保留。
		for name := range old {
			switch strings.ToLower(name) {
			case "antigravityusageenabled", "agybinpath", "agyproxyurl":
				delete(old, name)
			}
		}
		for key, value := range next {
			for name := range old {
				if strings.EqualFold(name, key) {
					delete(old, name)
				}
			}
			old[key] = value
		}
		data, err = json.MarshalIndent(old, "", "  ")
		if err != nil {
			return fmt.Errorf("无法编码合并后的代理配置")
		}
	}
	if err := replaceFile(path, append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("保存代理配置失败：%w", err)
	}
	return nil
}

// SaveConfigJSON 只合并磁盘配置和标准输入，避免将进程临时环境中的令牌写入文件。
func SaveConfigJSON(configPath string, input io.Reader) (ConfigSummary, error) {
	path, _, err := ConfigPath(configPath)
	if err != nil {
		return ConfigSummary{}, err
	}
	cfg := DefaultConfig()
	previous, err := readConfigFile(path, false, &cfg)
	if err != nil {
		return ConfigSummary{}, err
	}
	if err := applyConfigJSON(&cfg, input); err != nil {
		return ConfigSummary{}, err
	}
	if err := writeConfig(path, &cfg, previous); err != nil {
		return ConfigSummary{}, err
	}
	return cfg.summary(path), nil
}

// 直接解码到已有配置，缺省字段沿用原值，显式空字符串可用于清除令牌等字段。
func applyConfigJSON(cfg *Config, input io.Reader) error {
	if input == nil {
		return fmt.Errorf("请从标准输入传入 JSON 配置对象")
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(input, limit+1))
	if err != nil || len(data) > limit {
		return fmt.Errorf("无法读取标准输入或配置超过 1 MiB")
	}
	if err := json.Unmarshal(data, &cfg); err != nil || cfg == nil {
		return fmt.Errorf("标准输入必须是合法的 JSON 配置对象")
	}
	return nil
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

func (c Config) reportBase() (string, error) {
	base, err := NormalizeRelayURL(c.RelayURL)
	if err != nil {
		return "", err
	}
	if !model.ValidDeviceID(c.DeviceID) {
		return "", fmt.Errorf("deviceId 必须是有效的 URL 路径段，长度最多 128 个字符")
	}
	return base, nil
}

func (c Config) reportURL() (string, error) {
	base, err := c.reportBase()
	if err != nil {
		return "", err
	}
	return base + "/api/v1/devices/" + url.PathEscape(c.DeviceID) + "/report", nil
}

func (c Config) antigravityReportURL() (string, error) {
	base, err := c.reportBase()
	if err != nil {
		return "", err
	}
	return base + "/api/v1/usage/antigravity/report", nil
}

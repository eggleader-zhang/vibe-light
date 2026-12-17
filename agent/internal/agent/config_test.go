package agent

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNormalizeRelayURL(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{" \tHTTPS://relay.example/// \n", "https://relay.example"},
		{"http://localhost:8080/api/v1", "http://localhost:8080"},
		{"http://127.0.0.1:8080/API/V1/", "http://127.0.0.1:8080"},
		{"https://relay.example/home-hub/api/v1/", "https://relay.example/home-hub"},
		{"https://[::1]:8080/home-hub///Api/v1////", "https://[::1]:8080/home-hub"},
		{"https://relay.example/a%2Fb/api/v1", "https://relay.example/a%2Fb"},
		{"https://relay.example/api/v1/other", "https://relay.example/api/v1/other"},
		{"https://api/v1/", "https://api/v1"},
		{"https://relay.example/Api/V1/api/v1", "https://relay.example"},
	} {
		got, err := NormalizeRelayURL(tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("规范化 %q 得到 %q，期望 %q，错误 %v", tc.raw, got, tc.want, err)
		}
		if again, err := NormalizeRelayURL(got); err != nil || again != got {
			t.Error("重复规范化改变了地址")
		}
	}
	const secret = "secret-value"
	for _, raw := range []string{
		"", "   ", "//relay.example", "ftp://relay.example", "http://", "http://:80/",
		"http:///home-hub", "https://@relay.example", "https://user:secret-value@relay.example/",
		"https://secret-value@relay.example/", "https://relay.example/?token=secret-value",
		"https://relay.example/?", "https://relay.example/#", "https://relay.example/#secret-value",
		"http://bad host", "http://.invalid", "http://a..b", "https://-bad", "http://[bad]", "http://999.1.2.3",
		"https://relay.example:", "https://host:99999", "https://host:secret-value", "https://host/%zzsecret-value",
	} {
		got, err := NormalizeRelayURL(raw)
		if err == nil || got != "" || strings.Contains(err.Error(), secret) || !strings.Contains(err.Error(), "relayUrl") {
			t.Error("非法中转地址未被安全拒绝")
		}
	}
}

func TestReportURLUsesNormalizedBase(t *testing.T) {
	cfg := Config{RelayURL: " https://relay.example/home-hub/API/V1//// ", DeviceID: "中文 1#?%"}
	got, err := cfg.reportURL()
	if err != nil || got != "https://relay.example/home-hub/api/v1/devices/"+url.PathEscape(cfg.DeviceID)+"/report" {
		t.Fatalf("上报路径为 %q，错误 %v", got, err)
	}
	for _, invalid := range []string{"", "..", "a/b", "a\\b"} {
		cfg.DeviceID = invalid
		if _, err := cfg.reportURL(); err == nil {
			t.Errorf("设备标识 %q 可以改变上报路径", invalid)
		}
	}
}

func TestSaveConfigAtomic(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VIBE_CONFIG", "")
	path := filepath.Join(home, ".config", "vibe-agent", "config.json")
	cfg := Config{
		RelayURL: "  https://relay.example/home-hub/API/V1/// ", Token: "file-secret",
		DeviceID: "dev", DeviceName: "设备", SocketPath: "endpoint", DSHSessionsDir: "off",
	}
	if err := SaveConfig("", cfg); err != nil {
		t.Fatal(err)
	}
	checkMode := func(path string, mode os.FileMode) os.FileInfo {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != mode {
			t.Fatalf("权限为 %o，期望 %o", info.Mode().Perm(), mode)
		}
		return info
	}
	dir := filepath.Dir(path)
	checkMode(dir, 0700)
	checkMode(filepath.Dir(dir), 0700)
	original := checkMode(path, 0600)
	// Windows 下 Go 的 os.Stat 延迟加载文件标识，覆盖前先触发加载才能比较替换前后的实体。
	_ = os.SameFile(original, original)
	cfg.RelayURL = "https://relay.example/home-hub"
	var stored Config
	if json.Unmarshal(readTestFile(t, path), &stored) != nil || stored != cfg {
		t.Fatal("默认路径上的完整配置或规范化地址有误")
	}
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	cfg.DeviceName = "新设备"
	if err := SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	checkMode(dir, 0750)
	if os.SameFile(original, checkMode(path, 0600)) {
		t.Fatal("直接修改了原文件，未原子替换")
	}
	if json.Unmarshal(readTestFile(t, path), &stored) != nil || stored != cfg {
		t.Fatal("覆盖后的配置有误")
	}
	before := string(readTestFile(t, path))
	cfg.RelayURL = "https://user:file-secret@relay.example"
	if err := SaveConfig(path, cfg); err == nil || strings.Contains(err.Error(), cfg.Token) || string(readTestFile(t, path)) != before {
		t.Fatal("错误地址覆盖了原文件或泄露了令牌")
	}
	if err := SaveConfig(dir, stored); err == nil {
		t.Fatal("以目录为目标时未报错")
	}
	for _, base := range []string{dir, filepath.Dir(dir)} {
		entries, err := os.ReadDir(base)
		if err != nil || len(entries) != 1 {
			t.Fatal("保存过程残留了临时文件")
		}
	}
}

func TestSaveConfigEmptyRelayAndEnvironmentPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cfg")
	t.Setenv("VIBE_CONFIG", path)
	if err := SaveConfig("", Config{RelayURL: " "}); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path, true, DefaultConfig(), nil)
	if err != nil || cfg.RelayURL != "" {
		t.Fatal("未正确回退到环境变量指定的路径或未清空中转地址")
	}
	if _, err := os.Stat(path + ".vibe-bak"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("不应为代理的令牌配置创建额外备份")
	}
}

func TestAntigravityReportURL(t *testing.T) {
	cfg := Config{RelayURL: " https://relay.example/a%2Fb/API/V1/// ", DeviceID: "电脑 1"}
	if endpoint, err := cfg.antigravityReportURL(); err != nil || endpoint != "https://relay.example/a%2Fb/api/v1/usage/antigravity/report" {
		t.Fatalf("余量上报地址错误：%q，%v", endpoint, err)
	}
	for _, invalid := range []Config{
		{RelayURL: cfg.RelayURL, DeviceID: "../bad"},
		{RelayURL: "https://proxy-user:private@relay.example", DeviceID: "a"},
	} {
		if endpoint, err := invalid.antigravityReportURL(); err == nil || endpoint != "" || strings.Contains(err.Error(), "private") {
			t.Error("余量地址未安全校验中转服务和设备标识")
		}
	}
}

func TestAntigravityConfigOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, `{"antigravityUsageEnabled":false,"agyBinPath":"旧路径","agyProxyUrl":"http://old:password@host","future":42}`)
	env := map[string]string{"VIBE_AGY_BIN_PATH": "新路径", "VIBE_AGY_PROXY_URL": "http://new:private@proxy:8080"}
	lookup := func(key string) (string, bool) { v, ok := env[key]; return v, ok }
	for _, tc := range []struct {
		input string
		want  *bool
	}{
		{"", new(false)}, {" tRue ", new(true)}, {"1", new(true)}, {" FAlsE ", new(false)}, {"0", new(false)}, {" AuTo\t", nil},
	} {
		if tc.input != "" {
			env["VIBE_ANTIGRAVITY_USAGE_ENABLED"] = tc.input
		}
		cfg, err := loadConfig(path, true, Config{}, lookup)
		got := cfg.AntigravityUsageEnabled
		if err != nil || (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want ||
			cfg.AgyBinPath != "新路径" || cfg.AgyProxyURL != env["VIBE_AGY_PROXY_URL"] {
			t.Errorf("环境变量 %q 未正确覆盖文件配置", tc.input)
		}
	}
	env["VIBE_ANTIGRAVITY_USAGE_ENABLED"] = "invalid-private"
	if _, err := loadConfig(path, true, Config{}, lookup); err == nil || strings.Contains(err.Error(), "private") {
		t.Error("无效开关未被安全拒绝")
	}
	summary, err := SaveConfigJSON(path, strings.NewReader(`{"deviceName":"新设备"}`))
	if err != nil || summary.AntigravityUsageEnabled == nil || *summary.AntigravityUsageEnabled ||
		summary.AgyBinPath != "旧路径" || summary.AgyProxyURL != "http://***@host" {
		t.Fatal("增量保存没有保留余量配置或泄露了代理凭据")
	}
	if _, err := SaveConfigJSON(path, strings.NewReader(`{"antigravityUsageEnabled":null,"agyBinPath":"","agyProxyUrl":""}`)); err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	decodeFile(t, readTestFile(t, path), &fields)
	if fields["antigravityUsageEnabled"] != nil || fields["agyBinPath"] != nil || fields["agyProxyUrl"] != nil || string(fields["future"]) != "42" {
		t.Error("清空代理或恢复自动模式后仍有旧值，或误删了扩展字段")
	}
}

func TestAgyProxyRedaction(t *testing.T) {
	cfg := Config{AgyProxyURL: "https://proxy-user:p%40ssword@proxy:8888"}
	for _, message := range []string{"错误 proxy-user:p%40ssword@proxy", "错误 proxy-user:p@ssword", "p@ssword", "p%40ssword"} {
		if got := cfg.publicText(message); strings.Contains(got, "proxy-user") || strings.Contains(got, "ssword") {
			t.Error("错误提示回显了代理凭据")
		}
	}
	for _, tc := range []struct{ raw, want string }{
		{"http://proxy:8080", "http://proxy:8080"},
		{" http://private-user:private-pass@proxy:8080 ", "http://***@proxy:8080"},
		{"socks5://private-user:p%40ss@[::1]:8888/", "socks5://***@[::1]:8888"},
		{"https://private-user@proxy?token=private", "https://***@proxy"},
		{"http://private-user:private%zz@invalid host", "[已脱敏]"},
		{"private-user:private-pass@bad", "[已脱敏]"},
		{"invalid private credentials", "[已脱敏]"},
	} {
		cfg := Config{AgyProxyURL: tc.raw, Token: "device-secret", DeviceName: tc.raw + " device-secret", AgyBinPath: "path " + tc.raw}
		summary := cfg.summary(tc.raw)
		data, err := json.Marshal(summary)
		output := string(data) + cfg.publicText("错误 "+tc.raw+" device-secret") +
			cfg.publicText("https://private-user:private-pass@another.example:8888")
		if err != nil || summary.AgyProxyURL != tc.want || strings.Contains(output, "private") ||
			strings.Contains(output, "p%40ss") || strings.Contains(output, cfg.Token) {
			t.Error("代理摘要、路径或错误提示出现明文凭据或没有保留安全主机信息")
		}
	}
}

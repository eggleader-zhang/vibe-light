package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"home-hub-cloud/agent/internal/agent"
)

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertFields(t *testing.T, data []byte, keys ...string) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		t.Fatal("期望得到 JSON 对象")
	}
	for _, key := range keys {
		if _, ok := fields[key]; !ok {
			t.Errorf("结果缺少字段 %s", key)
		}
	}
	return fields
}

func TestManageHooksAndInspect(t *testing.T) {
	home := sidecarHome(t)
	cfgPath := filepath.Join(home, "agent.json")
	binary := filepath.Join(home, "O'Neill 的代理")
	oldBinary := filepath.Join(home, "旧版程序")
	codex, gemini := filepath.Join(home, "codex"), filepath.Join(home, "gemini")
	zcode := filepath.Join(home, "zcode.json")
	sessionDir := filepath.Join(home, "sessions")
	socket := filepath.Join(home, "test.sock")
	dirs := []string{"--codex-dir", codex, "--gemini-dir", gemini, "--zcode-config", zcode}
	for _, dir := range []string{codex, gemini, sessionDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := agent.Config{
		RelayURL: "https://relay.example/home-hub/API/V1///", Token: savedSecret, DeviceID: "new-id",
		DeviceName: "新设备", SocketPath: socket, DSHSessionsDir: sessionDir,
	}
	if err := agent.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	toml := filepath.Join(codex, "config.toml")
	codexHooks, geminiHooks := filepath.Join(codex, "hooks.json"), filepath.Join(gemini, "hooks.json")
	originals := map[string]string{
		toml:        "# 用户注释\n[features]\nhooks = false # 原设置\n",
		codexHooks:  `{"meta":9007199254740993,"hooks":{"Stop":[{"hooks":[{"command":"user-codex"}]}]}}`,
		geminiHooks: `{"meta":9007199254740993,"vibe-coding-light":{"Stop":[{"command":"user-antigravity"}]}}`,
		zcode:       `{"meta":9007199254740993,"hooks":{"Stop":[{"hooks":[{"command":"user-zcode"}]}]}}`,
	}
	for path, before := range originals {
		if err := os.WriteFile(path, []byte(before), 0600); err != nil {
			t.Fatal(err)
		}
	}
	manage := func(changed bool, args ...string) {
		t.Helper()
		data := runSidecar(t, "", false, append(args, dirs...)...)
		var result struct {
			OK      bool
			Results []struct {
				Harness             string
				Path                string
				Changed             bool
				FeatureHooksEnabled bool
			}
		}
		if json.Unmarshal(data, &result) != nil || !result.OK || len(result.Results) != 3 {
			t.Fatal("安装或卸载的结构化结果不完整")
		}
		want := map[string]string{"codex": codexHooks, "antigravity": geminiHooks, "zcode": zcode}
		for _, entry := range result.Results {
			if entry.Changed != changed || entry.Path != want[entry.Harness] || entry.Path == "" {
				t.Errorf("%s 安装或卸载的路径或变更标记错误", entry.Harness)
			}
			delete(want, entry.Harness)
		}
		if len(want) != 0 {
			t.Fatal("安装或卸载有遗漏")
		}
	}
	inspect := func(installed, mismatch bool) {
		t.Helper()
		rawBinary := home + string(filepath.Separator) + "." + string(filepath.Separator) + filepath.Base(binary)
		args := []string{"inspect", "--config", cfgPath, "--json", "--binary", rawBinary}
		data := runSidecar(t, "", false, append(args, dirs...)...)
		fields := assertFields(t, data, "configPath", "configExists", "relayUrl", "hasToken", "deviceId", "deviceName",
			"socketPath", "dshSessionsDir", "defaultDeviceId", "defaultDeviceName", "currentBinary", "daemonRunning", "harnesses")
		if fields["token"] != nil {
			t.Fatal("检查结果包含令牌字段")
		}
		harnesses := assertFields(t, fields["harnesses"], "codex", "antigravity", "dsh", "zcode")
		assertFields(t, harnesses["codex"], "detected", "hooksInstalled", "hooksPath", "configPath", "featureHooksEnabled", "pathMismatch")
		assertFields(t, harnesses["antigravity"], "detected", "hooksInstalled", "hooksPath", "pathMismatch")
		assertFields(t, harnesses["dsh"], "detected", "enabled", "sessionsDir")
		assertFields(t, harnesses["zcode"], "configPath", "hooksInstalled", "pathMismatch", "commands")
		var result agent.Inspection
		if json.Unmarshal(data, &result) != nil {
			t.Fatal("无法读取检查结果")
		}
		defaults := agent.DefaultConfig()
		if result.ConfigPath != cfgPath || !result.ConfigExists || result.RelayURL != "https://relay.example/home-hub" ||
			!result.HasToken || result.DeviceID != cfg.DeviceID || result.DeviceName != cfg.DeviceName || result.SocketPath != socket ||
			result.DSHSessionsDir != sessionDir || result.DefaultDeviceID != defaults.DeviceID || result.DefaultDeviceName != defaults.DeviceName ||
			result.CurrentBinary != binary || result.DaemonRunning {
			t.Fatal("设备或代理配置的检查结果有误")
		}
		h := result.Harnesses
		if !h.Codex.Detected || h.Codex.ConfigPath != toml || h.Codex.HooksPath != codexHooks || !h.Codex.FeatureHooksEnabled ||
			!h.Antigravity.Detected || h.Antigravity.HooksPath != geminiHooks || h.ZCode.ConfigPath != zcode ||
			!h.DSH.Detected || !h.DSH.Enabled || h.DSH.SessionsDir != sessionDir {
			t.Fatal("Harness 路径或功能检测错误")
		}
		for _, state := range []agent.HookInspection{h.Codex.HookInspection, h.Antigravity.HookInspection, h.ZCode.HookInspection} {
			if state.HooksInstalled != installed || state.PathMismatch != mismatch {
				t.Errorf("托管 Hook 安装状态或路径漂移判断错误：%+v", state)
			}
		}
		if len(h.ZCode.Commands) != len(zcodeEvents) {
			t.Fatal("ZCode 命令数量错误")
		}
		for i, entry := range h.ZCode.Commands {
			if entry.Event != zcodeEvents[i] || !strings.Contains(entry.Command, " hook --harness zcode --event "+entry.Event) ||
				!strings.Contains(entry.Command, "的代理") || !strings.Contains(entry.Command, socket) {
				t.Error("ZCode 未生成使用目标程序和端点的命令")
			}
		}
	}
	install := func(path string, changed bool) {
		t.Helper()
		manage(changed, "install", "--all", "zcode", "--config", cfgPath, "--binary", path, "--enable-codex-feature", "--json")
	}
	install(oldBinary, true)
	inspect(true, true)
	install(binary, true)
	inspect(true, false)
	install(binary, false)
	manage(true, "uninstall", "--all", "--json")
	inspect(false, false)
	manage(false, "uninstall", "--json", "--all")
	for path, before := range originals {
		if got := string(readFixture(t, path+".vibe-bak")); got != before {
			t.Errorf("%s 没有保留首次备份", filepath.Base(path))
		}
	}
	if string(readFixture(t, toml)) != strings.Replace(originals[toml], "false", "true", 1) {
		t.Fatal("卸载不应关闭 Codex 的通用 Hook 功能或改变其他配置")
	}
	for harness, path := range map[string]string{"codex": codexHooks, "antigravity": geminiHooks, "zcode": zcode} {
		after := readFixture(t, path)
		key := "hooks"
		if harness == "antigravity" {
			key = "vibe-coding-light"
		}
		fields := assertFields(t, after, key, "meta")
		events := assertFields(t, fields[key], "Stop")
		if string(fields["meta"]) != "9007199254740993" || !bytes.Contains(events["Stop"], []byte("user-"+harness)) ||
			events["SessionStart"] != nil || events["PreToolUse"] != nil || bytes.Contains(after, []byte("--harness")) {
			t.Errorf("卸载 %s 未正确清除空事件或破坏了用户设置", harness)
		}
	}
}

func TestInspectAndUninstallMissing(t *testing.T) {
	home := sidecarHome(t)
	path := filepath.Join(home, "missing.json")
	t.Setenv("VIBE_SOCKET_PATH", filepath.Join(home, "s"))
	for _, value := range []string{"off", filepath.Join(home, "custom")} {
		data := runSidecar(t, "", false, "inspect", "--config", path, "--dsh-sessions-dir", value)
		var result agent.Inspection
		current, err := os.Executable()
		if err != nil || json.Unmarshal(data, &result) != nil || result.ConfigExists || result.HasToken || result.CurrentBinary != current ||
			result.Harnesses.Codex.Detected || result.Harnesses.Antigravity.Detected || result.Harnesses.DSH.Detected ||
			result.Harnesses.DSH.Enabled != (value != "off") || result.Harnesses.ZCode.HooksInstalled ||
			len(result.Harnesses.ZCode.Commands) != len(zcodeEvents) {
			t.Fatal("首次检查结果或 dsh 开关错误")
		}
	}
	for _, target := range []string{"codex", "antigravity", "zcode", "--all"} {
		data := runSidecar(t, "", false, "uninstall", target, "--json", "--zcode-config", path)
		if !bytes.Contains(data, []byte(`"ok":true`)) || bytes.Contains(data, []byte(`"changed":true`)) {
			t.Fatal("卸载不存在的配置未返回无变更")
		}
	}
	manual := runSidecar(t, "", false, "install", "zcode", "--json")
	if !bytes.Contains(manual, []byte(`"commands"`)) || bytes.Count(manual, []byte("--harness zcode")) != len(zcodeEvents) {
		t.Fatal("手动安装 ZCode 未返回完整命令")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("检查或卸载创建了缺失文件")
	}
	if entries, err := os.ReadDir(home); err != nil || len(entries) != 0 {
		t.Fatal("检查或卸载创建了无关目录或文件")
	}
}

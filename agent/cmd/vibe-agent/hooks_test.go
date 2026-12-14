package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var zcodeEvents = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PermissionRequest", "PostToolUse", "PostToolUseFailure", "Stop"}

func TestPrintHooksZCode(t *testing.T) {
	isolatedAgentHome(t)
	for _, test := range []struct{ goos, binary, socket, quotedBinary, quotedSocket string }{
		{"windows", `C:\Program Files\代理\vibe-agent.exe`, `C:\本机 端点\daemon.addr`, `cmd.exe /d /c "C:\Program Files\代理\vibe-agent.exe"`, `"C:\本机 端点\daemon.addr"`},
		{"darwin", `/用户/O'Neill/vibe-agent`, `/端点/O'Neill/daemon.sock`, `'/用户/O'\''Neill/vibe-agent'`, `'/端点/O'\''Neill/daemon.sock'`},
		{"linux", `/opt/我的工具/vibe-agent`, `/本机 端点/daemon.sock`, `'/opt/我的工具/vibe-agent'`, `'/本机 端点/daemon.sock'`},
	} {
		t.Run(test.goos, func(t *testing.T) {
			args := []string{"print-hooks", "--os", test.goos, "zcode", "--binary", test.binary}
			assertZCodeCommands(t, test.goos, agentOutput(t, args...), test.quotedBinary, "")
			assertZCodeCommands(t, test.goos, agentOutput(t, append(args, "--socket", test.socket)...), test.quotedBinary, test.quotedSocket)
		})
	}
}

func TestPrintHooksConfig(t *testing.T) {
	home := isolatedAgentHome(t)
	config := filepath.Join(home, "代理配置.json")
	writeConfig := func(socket string) {
		t.Helper()
		data, err := json.Marshal(map[string]string{"socketPath": socket})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(config, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	nativeSocket := filepath.Join(home, "指定 端点")
	defaultSocket := "/tmp/vibe-agent.sock"
	goos, foreignSocket, quotedForeignSocket := "windows", `D:\本机 端点\daemon.addr`, `"D:\本机 端点\daemon.addr"`
	if runtime.GOOS == "windows" {
		defaultSocket = filepath.Join(home, "vibe-agent", "daemon.addr")
		goos, foreignSocket, quotedForeignSocket = "linux", "/本机 端点/daemon.sock", `'/本机 端点/daemon.sock'`
	}
	writeConfig(nativeSocket)
	if got := agentOutput(t, "--config", config, "print-hooks", "zcode"); strings.Count(got, "--socket ") != len(zcodeEvents) || !strings.Contains(got, nativeSocket) {
		t.Fatalf("生成命令未采用代理配置中的端点：%s", got)
	}
	writeConfig(defaultSocket)
	if got := agentOutput(t, "print-hooks", "zcode", "--config", config); strings.Contains(got, "--socket") {
		t.Fatalf("生成命令包含默认端点：%s", got)
	}
	for _, harness := range []string{"codex", "antigravity", "zcode"} {
		args := []string{"print-hooks", harness, "--os", "windows", "--binary", `C:\工具\vibe-agent.exe`, "--config", config}
		if got := agentOutput(t, args...); strings.Contains(got, "--socket") || strings.Contains(got, "cmd.exe") ||
			!strings.Contains(got, "vibe-agent.exe hook --harness "+harness+" --event PreToolUse --vibe-agent-managed") {
			t.Errorf("%s 的 Windows 默认命令有误：%s", harness, got)
		}
		if got := agentOutput(t, append(args, "--socket", `D:\用户 端点\custom.addr`)...); !strings.Contains(got, "cmd.exe /d /c ") ||
			!strings.Contains(got, " --socket ") || !strings.Contains(got, "custom.addr") {
			t.Errorf("%s 的 Windows 自定义端点命令有误：%s", harness, got)
		}
	}
	want := len(zcodeEvents)
	if runtime.GOOS == "windows" {
		want = 0
	}
	if got := agentOutput(t, "print-hooks", "zcode", "--config", config, "--socket", defaultSocket); strings.Count(got, "--socket ") != want {
		t.Fatalf("显式指定默认端点时命令有误：%s", got)
	}
	writeConfig(foreignSocket)
	if got := agentOutput(t, "print-hooks", "zcode", "--os", goos, "--config", config); strings.Count(got, "--socket "+quotedForeignSocket) != len(zcodeEvents) {
		t.Fatalf("跨平台命令未保留目标端点路径：%s", got)
	}
}

func TestPrintHooksOtherHarnesses(t *testing.T) {
	isolatedAgentHome(t)
	for _, test := range []struct{ harness, key, marker string }{
		{"codex", "hooks", "SessionEnd"},
		{"antigravity", "vibe-coding-light", "ask_question"},
	} {
		t.Run(test.harness, func(t *testing.T) {
			output := agentOutput(t, "print-hooks", test.harness, "--os", "linux", "--binary", "/opt/vibe-agent")
			var config map[string]json.RawMessage
			if err := json.Unmarshal([]byte(output), &config); err != nil {
				t.Fatalf("解析 %s 配置失败：%v\n%s", test.harness, err, output)
			}
			section := string(config[test.key])
			if !strings.Contains(section, test.marker) || !strings.Contains(section, "'/opt/vibe-agent' hook --harness "+test.harness+" --event PreToolUse") {
				t.Fatalf("%s Hook 配置有误：%s", test.harness, output)
			}
		})
	}
}

func TestPrintHooksHelp(t *testing.T) {
	var stderr bytes.Buffer
	if err := run([]string{"print-hooks", "zcode", "--help"}, nil, io.Discard, &stderr); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("帮助命令返回错误 %v", err)
	}
	for _, text := range []string{"<zcode|codex|antigravity>", "-binary", "-socket", "-config", "-os"} {
		if !strings.Contains(stderr.String(), text) {
			t.Errorf("帮助中缺少 %s", text)
		}
	}
	for _, args := range [][]string{{"print-hooks"}, {"print-hooks", "zcode", "codex"}, {"print-hooks", "unknown"}, {"print-hooks", "zcode", "--os", "freebsd"}} {
		if err := run(args, nil, io.Discard, io.Discard); err == nil {
			t.Errorf("接受了无效参数 %v", args)
		}
	}
}

func TestInstallZCodePrintsWithoutWriting(t *testing.T) {
	home := isolatedAgentHome(t)
	binary := filepath.Join(home, "vibe-agent")
	output := agentOutput(t, "install", "zcode", "--binary", binary)
	if want := agentOutput(t, "print-hooks", "zcode", "--binary", binary); output != want || !strings.Contains(output, "Settings → Hooks") {
		t.Fatalf("安装引导有误：%s", output)
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("手动安装模式创建了文件，得到 %v，错误 %v", entries, err)
	}
}

func TestInstallZCodeConfig(t *testing.T) {
	home := isolatedAgentHome(t)
	config := filepath.Join(home, "zcode.json")
	data := `{"meta":{"custom":true},"hooks":{"SessionEnd":[{"hooks":[{"command":"user-close"}]}],"PreToolUse":[{"hooks":[{"command":"user-command","custom":123}]}]}}`
	if err := os.WriteFile(config, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"install", "--binary", filepath.Join(home, "vibe agent"), "zcode", "--zcode-config", config}
	if output := agentOutput(t, args...); !strings.Contains(output, "已配置 ZCode Hook 文件 "+config) {
		t.Fatalf("安装输出有误：%s", output)
	}
	first, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	var installed struct {
		Meta  json.RawMessage            `json:"meta"`
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(first, &installed); err != nil {
		t.Fatal(err)
	}
	for _, event := range zcodeEvents {
		if count := strings.Count(string(installed.Hooks[event]), "--harness zcode --event "+event); count != 1 {
			t.Errorf("%s 的代理 Hook 数量为 %d，配置 %s", event, count, installed.Hooks[event])
		}
	}
	if len(installed.Hooks) != len(zcodeEvents)+1 || strings.Contains(string(installed.Hooks["SessionEnd"]), "--harness zcode") ||
		!strings.Contains(string(installed.Hooks["SessionEnd"]), "user-close") || !strings.Contains(string(installed.Hooks["PreToolUse"]), `"custom": 123`) ||
		!strings.Contains(string(installed.Meta), `"custom": true`) {
		t.Fatalf("已有配置发生变化：%s", first)
	}
	agentOutput(t, args...)
	if again, err := os.ReadFile(config); err != nil || !bytes.Equal(first, again) {
		t.Fatalf("重复安装改变了配置：%s，错误 %v", again, err)
	}
	invalid := []byte(`{"hooks":{"Stop":{}}}`)
	if err := os.WriteFile(config, invalid, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(args, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("接受了无效的 Stop Hook 分组")
	}
	if after, err := os.ReadFile(config); err != nil || !bytes.Equal(after, invalid) {
		t.Fatalf("安装失败后覆盖了配置：%s，错误 %v", after, err)
	}
}

func TestInstallAll(t *testing.T) {
	home := isolatedAgentHome(t)
	codex, antigravity := filepath.Join(home, "codex"), filepath.Join(home, "antigravity")
	zcode := filepath.Join(home, "zcode", "hooks.json")
	output := agentOutput(t, "install", "--all", "--codex-dir", codex, "--gemini-dir", antigravity, "--zcode-config", zcode)
	for _, dir := range []string{codex, antigravity} {
		data, err := os.ReadFile(filepath.Join(dir, "hooks.json"))
		if err != nil || !bytes.Contains(data, []byte("--harness "+filepath.Base(dir))) {
			t.Fatalf("%s 安装配置有误：%s，错误 %v", dir, data, err)
		}
	}
	if _, err := os.Stat(filepath.Dir(zcode)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("--all 写入了 ZCode 配置目录，错误 %v", err)
	}
	if !strings.HasSuffix(output, "如需配置 ZCode，请运行 vibe-agent print-hooks zcode。\n") || strings.Contains(output, "--harness zcode") {
		t.Fatalf("--all 提示有误：%s", output)
	}
}

func TestZCodeHookExit(t *testing.T) {
	const child = "VIBE_AGENT_TEST_HOOK_PROCESS"
	if os.Getenv(child) == "1" {
		os.Args = append(os.Args[:1], flag.Args()...)
		main()
		os.Exit(0)
	}
	socket := filepath.Join(t.TempDir(), "s")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestZCodeHookExit$", "--",
		"hook", "--harness", "zcode", "--socket", socket)
	cmd.Env = append(os.Environ(), child+"=1")
	cmd.Stdin = strings.NewReader(`{"event":"PermissionRequest","sessionId":"z"}`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("ZCode Hook 退出错误 %v，标准输出 %q，标准错误 %q", err, stdout.String(), stderr.String())
	}
}

func isolatedAgentHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(key, home)
	}
	t.Setenv("VIBE_CONFIG", "")
	t.Setenv("VIBE_SOCKET_PATH", "")
	if err := os.Unsetenv("VIBE_SOCKET_PATH"); err != nil {
		t.Fatal(err)
	}
	return home
}

func agentOutput(t *testing.T, args ...string) string {
	t.Helper()
	var output, stderr bytes.Buffer
	if err := run(args, nil, &output, &stderr); err != nil || stderr.Len() != 0 {
		t.Fatalf("执行 %q 失败，标准错误 %q，错误 %v", args, stderr.String(), err)
	}
	return output.String()
}

func assertZCodeCommands(t *testing.T, goos, output, binary, socket string) {
	t.Helper()
	if strings.Count(output, " hook --harness zcode --event ") != len(zcodeEvents) || strings.Contains(output, "SessionEnd") {
		t.Fatalf("ZCode 事件有误：%s", output)
	}
	if socket != "" {
		socket = " --socket " + socket
	}
	suffix := " --vibe-agent-managed" + socket
	if goos == "windows" {
		suffix = socket + " --vibe-agent-managed"
	}
	for _, event := range zcodeEvents {
		line := binary + " hook --harness zcode --event " + event + suffix
		if !strings.Contains(output, "\n"+event+"\n"+line+"\n") {
			t.Errorf("缺少命令 %q，得到 %s", line, output)
		}
	}
}

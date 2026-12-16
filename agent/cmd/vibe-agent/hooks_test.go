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

	"home-hub-cloud/agent/internal/agent"
)

var claudeEvents = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PermissionRequest", "PostToolUse",
	"PostToolUseFailure", "Stop", "SessionEnd", "Notification",
}

func TestPrintHooksClaude(t *testing.T) {
	isolatedAgentHome(t)
	for _, test := range []struct{ goos, binary, socket, quotedBinary, quotedSocket string }{
		{"windows", `C:\Program Files\代理\vibe-agent.exe`, `C:\本机 端点\daemon.addr`, `cmd.exe /d /c "C:\Program Files\代理\vibe-agent.exe"`, `"C:\本机 端点\daemon.addr"`},
		{"darwin", `/用户/O'Neill/vibe-agent`, `/端点/O'Neill/daemon.sock`, `'/用户/O'\''Neill/vibe-agent'`, `'/端点/O'\''Neill/daemon.sock'`},
		{"linux", `/opt/我的工具/vibe-agent`, `/本机 端点/daemon.sock`, `'/opt/我的工具/vibe-agent'`, `'/本机 端点/daemon.sock'`},
	} {
		t.Run(test.goos, func(t *testing.T) {
			args := []string{"print-hooks", "--os", test.goos, "claude", "--binary", test.binary}
			assertClaudeCommands(t, test.goos, agentOutput(t, args...), test.quotedBinary, "")
			assertClaudeCommands(t, test.goos, agentOutput(t, append(args, "--socket", test.socket)...), test.quotedBinary, test.quotedSocket)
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
	for _, command := range printedClaudeHooks(t, agentOutput(t, "--config", config, "print-hooks", "claude")) {
		if !strings.Contains(command, "--socket ") || !strings.Contains(command, nativeSocket) {
			t.Fatalf("生成命令未采用代理配置中的端点：%s", command)
		}
	}
	writeConfig(defaultSocket)
	if got := agentOutput(t, "print-hooks", "claude", "--config", config); strings.Contains(got, "--socket") {
		t.Fatalf("生成命令包含默认端点：%s", got)
	}
	for _, harness := range []string{"codex", "antigravity", "claude"} {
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
	want := len(claudeEvents)
	if runtime.GOOS == "windows" {
		want = 0
	}
	if got := agentOutput(t, "print-hooks", "claude", "--config", config, "--socket", defaultSocket); strings.Count(got, "--socket ") != want {
		t.Fatalf("显式指定默认端点时命令有误：%s", got)
	}
	writeConfig(foreignSocket)
	output := agentOutput(t, "print-hooks", "claude", "--os", goos, "--config", config)
	for _, command := range printedClaudeHooks(t, output) {
		if !strings.Contains(command, "--socket "+quotedForeignSocket) {
			t.Fatalf("跨平台命令未保留目标端点路径：%s", command)
		}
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
	if err := run([]string{"print-hooks", "claude", "--help"}, nil, io.Discard, &stderr); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("帮助命令返回错误 %v", err)
	}
	for _, text := range []string{"<codex|antigravity|claude>", "-binary", "-socket", "-config", "-os"} {
		if !strings.Contains(stderr.String(), text) {
			t.Errorf("帮助中缺少 %s", text)
		}
	}
	for _, args := range [][]string{{"print-hooks"}, {"print-hooks", "claude", "codex"}, {"print-hooks", "unknown"}, {"print-hooks", "claude", "--os", "freebsd"}} {
		if err := run(args, nil, io.Discard, io.Discard); err == nil {
			t.Errorf("接受了无效参数 %v", args)
		}
	}
}

func TestClaudeConfigDir(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("VIBE_SOCKET_PATH", filepath.Join(home, "s"))
	custom := filepath.Join(home, "Claude 配置")
	explicit := filepath.Join(home, "指定配置")
	check := func(dir string, detected, installed bool, args ...string) {
		t.Helper()
		output := agentOutput(t, append([]string{"inspect", "--json"}, args...)...)
		var result agent.Inspection
		if err := json.Unmarshal([]byte(output), &result); err != nil {
			t.Fatal(err)
		}
		got := result.Harnesses.Claude
		if got.Detected != detected || got.HooksInstalled != installed || got.HooksPath != filepath.Join(dir, "settings.json") {
			t.Fatalf("Claude Code 目录检测有误：%+v", got)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "  \t")
	check(filepath.Join(home, ".claude"), false, false)
	t.Setenv("CLAUDE_CONFIG_DIR", "  "+custom+" \t")
	check(custom, false, false)
	if err := os.Mkdir(custom, 0700); err != nil {
		t.Fatal(err)
	}
	check(custom, true, false)
	agentOutput(t, "install", "claude")
	check(custom, true, true)
	check(explicit, false, false, "--claude-dir", explicit)
	agentOutput(t, "uninstall", "claude")
	check(custom, true, false)
}

func TestInstallClaudeSettings(t *testing.T) {
	home := isolatedAgentHome(t)
	config := filepath.Join(home, "settings.json")
	data := `{"meta":{"custom":true},"hooks":{"SessionEnd":[{"hooks":[{"command":"user-close"}]}],"PreToolUse":[{"hooks":[{"command":"user-command","custom":123}]}]}}`
	if err := os.WriteFile(config, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"install", "--binary", filepath.Join(home, "vibe agent"), "claude", "--claude-dir", home}
	if output := agentOutput(t, args...); !strings.Contains(output, "已配置 Claude Code Hook 文件 "+config) {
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
	for _, event := range claudeEvents {
		if count := strings.Count(string(installed.Hooks[event]), "--harness claude --event "+event); count != 1 {
			t.Errorf("%s 的代理 Hook 数量为 %d，配置 %s", event, count, installed.Hooks[event])
		}
	}
	if len(installed.Hooks) != len(claudeEvents) || bytes.Contains(first, []byte("--socket")) ||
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
	claude := filepath.Join(home, ".claude", "settings.json")
	output := agentOutput(t, "install", "--all", "--codex-dir", codex, "--gemini-dir", antigravity)
	for harness, path := range map[string]string{
		"codex": filepath.Join(codex, "hooks.json"), "antigravity": filepath.Join(antigravity, "hooks.json"), "claude": claude,
	} {
		data := readFixture(t, path)
		if !bytes.Contains(data, []byte("--harness "+harness)) || !strings.Contains(output, path) {
			t.Fatalf("%s 安装配置有误：%s，输出 %s", harness, data, output)
		}
	}
}

func TestClaudeHookExit(t *testing.T) {
	const child = "VIBE_AGENT_TEST_HOOK_PROCESS"
	if os.Getenv(child) == "1" {
		os.Args = append(os.Args[:1], flag.Args()...)
		main()
		os.Exit(0)
	}
	socket := filepath.Join(t.TempDir(), "s")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestClaudeHookExit$", "--",
		"hook", "--harness", "claude", "--event", "PermissionRequest", "--vibe-agent-managed", "--socket", socket)
	cmd.Env = append(os.Environ(), child+"=1")
	cmd.Stdin = strings.NewReader(`{"session_id":"s","tool_name":"Bash"}`)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("Claude Hook 退出错误 %v，标准输出 %q，标准错误 %q", err, stdout.String(), stderr.String())
	}
}

func isolatedAgentHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA"} {
		t.Setenv(key, home)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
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

func printedClaudeHooks(t *testing.T, output string) map[string]string {
	t.Helper()
	var config struct {
		Hooks map[string][]struct {
			Matcher json.RawMessage
			Hooks   []struct {
				Type, Command string
				Timeout       int
			}
		}
	}
	if err := json.Unmarshal([]byte(output), &config); err != nil || len(config.Hooks) != len(claudeEvents) {
		t.Fatalf("Claude Code Hook 配置有误：%s，错误 %v", output, err)
	}
	commands := make(map[string]string)
	for _, event := range claudeEvents {
		groups := config.Hooks[event]
		if len(groups) != 1 || len(groups[0].Hooks) != 1 {
			t.Fatalf("%s 的 Hook 数量有误：%+v", event, groups)
		}
		matcher := ""
		if event == "Notification" {
			matcher = `"elicitation_dialog"`
		}
		hook := groups[0].Hooks[0]
		if string(groups[0].Matcher) != matcher || hook.Type != "command" || hook.Timeout != 5 {
			t.Errorf("%s 的 Hook 分组有误：%+v", event, groups[0])
		}
		commands[event] = hook.Command
	}
	return commands
}

func assertClaudeCommands(t *testing.T, goos, output, binary, socket string) {
	t.Helper()
	if socket != "" {
		socket = " --socket " + socket
	}
	suffix := " --vibe-agent-managed" + socket
	if goos == "windows" {
		suffix = socket + " --vibe-agent-managed"
	}
	for event, command := range printedClaudeHooks(t, output) {
		want := binary + " hook --harness claude --event " + event + suffix
		if command != want {
			t.Errorf("得到命令 %q，期望 %q", command, want)
		}
	}
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"home-hub-cloud/agent/internal/testhttp"
)

func TestInspectDaemon(t *testing.T) {
	home := t.TempDir()
	t.Setenv("VIBE_AGY_BIN_PATH", filepath.Join(home, "missing-agy"))
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("VIBE_RELAY_URL", "http://localhost:8080/api/v1")
	socket := filepath.Join(home, "s")
	t.Setenv("VIBE_SOCKET_PATH", socket)
	options := InspectOptions{ConfigPath: filepath.Join(home, "agent.json")}
	initial, err := Inspect(t.Context(), options)
	if err != nil || initial.DaemonRunning || initial.ConfigExists {
		t.Fatalf("不存在配置和端点时的检测错误：%v", err)
	}

	listener, err := listenLocal(socket)
	query := QueryStatus
	if errors.Is(err, os.ErrPermission) {
		t.Log("当前环境禁止绑定本机端点，通过内存连接验证探测请求")
		pipe, client := testhttp.Pipe()
		listener = &localListener{Listener: pipe}
		local := &localClient{Client: client, baseURL: "http://vibe-agent"}
		defer local.CloseIdleConnections()
		query = func(ctx context.Context, path string) (StatusSnapshot, error) {
			if path != socket {
				t.Error("未探测配置指定的本机端点")
			}
			return queryStatus(ctx, local)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	actions := make(chan int, 3)
	actions <- http.StatusOK
	actions <- http.StatusUnauthorized
	actions <- 0
	server := http.Server{Handler: listener.handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/status" {
			t.Error("本机检测方法或路径有误")
		}
		switch code := <-actions; code {
		case http.StatusOK:
			_, _ = w.Write([]byte(`{"connected":false,"agents":[]}`))
		case 0:
			<-r.Context().Done()
		default:
			w.WriteHeader(code)
		}
	}))}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	defer func() {
		_ = server.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	}()
	for i, want := range []bool{true, false, false} {
		start := time.Now()
		result, err := inspect(t.Context(), options, query)
		if err != nil || result.DaemonRunning != want || result.RelayURL != "http://localhost:8080" || time.Since(start) > time.Second {
			t.Errorf("第 %d 次探测结果 %v，期望 %v，错误 %v", i+1, result.DaemonRunning, want, err)
		}
	}
	if len(actions) != 0 {
		t.Error("探测没有访问本机状态端点")
	}
}

func TestInspectAntigravityCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VIBE_RELAY_URL", "http://localhost:8080")
	t.Setenv("VIBE_SOCKET_PATH", filepath.Join(home, "s"))
	t.Setenv("VIBE_AGY_PROXY_URL", "http://user:secret@proxy:8080")
	trace := filepath.Join(home, "calls")
	t.Setenv("VIBE_TEST_AGY_TRACE", trace)
	binary := agyTestBinary(t, "inspect")
	options := InspectOptions{ConfigPath: filepath.Join(home, "cfg"), ClaudeDir: home}
	for _, tc := range []struct {
		mode, path         string
		installed, enabled bool
	}{
		{"auto", binary, true, true}, {"false", binary, true, false},
		{"auto", trace + "-missing", false, false}, {"true", trace + "-missing", false, true},
	} {
		t.Setenv("VIBE_ANTIGRAVITY_USAGE_ENABLED", tc.mode)
		t.Setenv("VIBE_AGY_BIN_PATH", tc.path)
		result, err := Inspect(t.Context(), options)
		got := result.Harnesses.Antigravity
		if err != nil || got.CLIInstalled != tc.installed || got.UsageEnabled != tc.enabled ||
			got.UsageSupported != tc.installed || (got.CLIPath == binary) != tc.installed ||
			(got.CLIVersion == "1.5.32") != tc.installed || result.AgyProxyURL != "http://***@proxy:8080" {
			t.Errorf("模式 %s 下 CLI 探测错误：%+v，%v", tc.mode, got, err)
		}
	}
	if got := string(readTestFile(t, trace)); got != "--version\n--version\n" {
		t.Errorf("inspect 执行了额外的命令：%q", got)
	}
}

func TestHookBinaryMatches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "O'Neill 的程序")
	old := filepath.Join(dir, "old")
	for _, goos := range []string{"windows", "darwin", "linux"} {
		for _, harness := range []string{Codex, Antigravity, Claude} {
			command, err := buildHookCommandForOS(goos, path, old, harness, preToolUse)
			if err != nil || !hookBinaryMatches(command, path) || hookBinaryMatches(command, old) {
				t.Errorf("%s 的 %s Hook 可执行路径识别错误", goos, harness)
			}
		}
	}
	if runtime.GOOS != "windows" {
		writeTestFile(t, path, "")
		if err := os.Symlink(path, old); err != nil {
			t.Fatal(err)
		}
		if !hookBinaryMatches(shellQuote(old)+" hook --harness codex", path) {
			t.Fatal("同一程序的符号链接被误报为路径漂移")
		}
	}
}

func TestWindowsHookMigration(t *testing.T) {
	const (
		bare   = `C:\Users\张三\vibe-agent.exe`
		spaced = `C:\Users\John Doe\vibe-agent.exe`
	)
	for _, harness := range []string{Codex, Antigravity, Claude} {
		t.Run(harness, func(t *testing.T) {
			dir := t.TempDir()
			options := InstallOptions{
				Codex: harness == Codex, Antigravity: harness == Antigravity, Claude: harness == Claude,
				CodexDir: dir, GeminiDir: dir, ClaudeDir: dir,
			}
			target := options.targets()[0]
			key := "hooks"
			if harness == Antigravity {
				key = "vibe-coding-light"
			}
			args := " hook --harness " + harness + " --event PreToolUse --vibe-agent-managed"
			plain := bare + args
			wrapped := `cmd.exe /d /c "` + spaced + `"` + args
			legacy := `"` + bare + `"` + args + ` --socket "C:\用户 数据\daemon.addr"`
			legacySpaced := `"` + spaced + `"` + args
			user := plain + " && user-command"
			seed := func(commands ...string) {
				t.Helper()
				hooks := []commandHook{{Type: "command", Command: user}}
				for _, command := range commands {
					hooks = append(hooks, commandHook{Type: "command", Command: command, Timeout: 2})
				}
				data, err := json.Marshal(map[string]map[string][]matchedHooks{key: {preToolUse: {{Hooks: hooks}}}})
				if err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, target.path, string(data))
			}
			check := func(binary string, want HookInspection) {
				t.Helper()
				if got, err := target.inspect("windows", binary); err != nil || got != want {
					t.Fatalf("检查 %q 得到 %+v，期望 %+v，错误 %v", binary, got, want, err)
				}
			}
			for _, test := range []struct{ binary, old, want string }{
				{bare, legacy, plain}, {spaced, legacySpaced, wrapped},
			} {
				seed(test.old)
				if !hookBinaryMatches(test.old, test.binary) {
					t.Fatal("未提取出旧版命令的程序路径")
				}
				check(test.binary, HookInspection{HooksInstalled: true, PathMismatch: true})
				for _, changed := range []bool{true, false} {
					result, err := target.apply("windows", test.binary, defaultSocketPath(), false, false)
					if err != nil || result.Changed != changed {
						t.Fatalf("迁移或重复安装的变更标记为 %t，期望 %t，错误 %v", result.Changed, changed, err)
					}
				}
				var root map[string]map[string]json.RawMessage
				var groups []matchedHooks
				decodeFile(t, readTestFile(t, target.path), &root)
				decodeFile(t, root[key][preToolUse], &groups)
				if len(groups) != 2 || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Command != user ||
					len(groups[1].Hooks) != 1 || groups[1].Hooks[0].Command != test.want || groups[1].Hooks[0].Timeout != 5 {
					t.Fatalf("迁移后命令错误或重复：%+v", groups)
				}
				check(test.binary, HookInspection{HooksInstalled: true})
				check(`D:\other.exe`, HookInspection{HooksInstalled: true, PathMismatch: true})
			}

			seed(legacy, legacySpaced, plain, wrapped)
			if err := Uninstall(options, io.Discard); err != nil {
				t.Fatal(err)
			}
			var remaining map[string]map[string][]matchedHooks
			decodeFile(t, readTestFile(t, target.path), &remaining)
			groups := remaining[key][preToolUse]
			if len(groups) != 1 || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Command != user {
				t.Fatalf("卸载后未仅保留用户命令：%+v", groups)
			}
			check(bare, HookInspection{})
		})
	}
}

func TestUninstallMixedGroup(t *testing.T) {
	for _, harness := range []string{Codex, Antigravity, Claude} {
		t.Run(harness, func(t *testing.T) {
			command, err := buildHookCommandForOS("linux", "/opt/old", "", harness, preToolUse)
			if err != nil {
				t.Fatal(err)
			}
			group := "hooks"
			if harness == Antigravity {
				group = "vibe-coding-light"
			}
			dir := t.TempDir()
			options := InstallOptions{
				Codex: harness == Codex, Antigravity: harness == Antigravity, Claude: harness == Claude,
				CodexDir: dir, GeminiDir: dir, ClaudeDir: dir,
			}
			path := options.targets()[0].path
			writeTestFile(t, path, `{"extra":true,"`+group+`":{"PreToolUse":[
				{"matcher":"Bash","extra":9007199254740993,"hooks":[
					{"command":"`+command+`"},{"command":"user-action","extra":123},
					{"type":"custom","command":"`+command+`"}
				]},
				{"matcher":"other","hooks":[{"command":"`+command+`"}]}
			]}}`)
			if err := Uninstall(options, io.Discard); err != nil {
				t.Fatal(err)
			}
			var root map[string]json.RawMessage
			var events map[string][]struct {
				Matcher string
				Extra   int64
				Hooks   []struct {
					Type, Command string
					Extra         int
				}
			}
			after := readTestFile(t, path)
			decodeFile(t, after, &root)
			decodeFile(t, root[group], &events)
			groups := events[preToolUse]
			if string(root["extra"]) != "true" || len(groups) != 1 || groups[0].Matcher != "Bash" ||
				groups[0].Extra != 9007199254740993 || len(groups[0].Hooks) != 2 ||
				groups[0].Hooks[0].Command != "user-action" || groups[0].Hooks[0].Extra != 123 ||
				groups[0].Hooks[1].Type != "custom" || groups[0].Hooks[1].Command != command {
				t.Fatal("卸载未正确保留用户自定义命令和分组扩展字段")
			}
			if err := Uninstall(options, io.Discard); err != nil || string(readTestFile(t, path)) != string(after) {
				t.Fatal("重复卸载修改了用户配置")
			}
		})
	}
}

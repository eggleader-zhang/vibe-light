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
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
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

func TestHookBinaryMatches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "O'Neill 的程序")
	old := filepath.Join(dir, "old")
	for _, goos := range []string{"windows", "darwin", "linux"} {
		for _, harness := range []string{Codex, Antigravity, ZCode} {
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

func TestUninstallMixedGroup(t *testing.T) {
	for _, harness := range []string{Codex, Antigravity, ZCode} {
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
			path := filepath.Join(dir, "hooks.json")
			writeTestFile(t, path, `{"extra":true,"`+group+`":{"PreToolUse":[
				{"matcher":"Bash","extra":9007199254740993,"hooks":[
					{"command":"`+command+`"},{"command":"user-action","extra":123},
					{"type":"custom","command":"`+command+`"}
				]},
				{"matcher":"other","hooks":[{"command":"`+command+`"}]}
			]}}`)
			options := InstallOptions{
				Codex: harness == Codex, Antigravity: harness == Antigravity, ZCode: harness == ZCode,
				CodexDir: dir, GeminiDir: dir, ZCodeConfig: path,
			}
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

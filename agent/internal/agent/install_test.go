package agent

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildHookCommandForOS(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			binary, socket := "/用户/O'Neill/vibe agent", "/本机 端点/a.sock"
			want := `'/用户/O'\''Neill/vibe agent' hook --harness codex --event PreToolUse --socket '/本机 端点/a.sock' # 由 vibe-agent 管理`
			if goos == "windows" {
				binary, socket = `C:\Program Files\O'Neill\vibe-agent.exe`, `C:\Users\张 三\daemon.addr`
				want = `"C:\Program Files\O'Neill\vibe-agent.exe" hook --harness codex --event PreToolUse --vibe-agent-managed --socket "C:\Users\张 三\daemon.addr"`
			}
			command, err := buildHookCommandForOS(goos, binary, socket, Codex, preToolUse)
			if err != nil || command != want || !isManagedHookCommand(command, Codex, preToolUse) {
				t.Fatalf("生成命令 %q，期望 %q，错误 %v", command, want, err)
			}
			other := []string{`"C:\Program Files\vibe-agent.exe" hook --harness codex --event PreToolUse --socket "C:\User Files\daemon.addr"`,
				`/old/vibe-agent hook --harness codex && user-command`, `vibe-agent status`,
				"user-command && " + command, "user-command" + codexMarker}
			if goos == "windows" {
				other = append(other, command+" & user-command", strings.Replace(command, "PreToolUse", "Stop", 1))
				if _, err := buildHookCommandForOS(goos, binary, `C:\非法"文件`, Codex, preToolUse); err == nil {
					t.Fatal("接受了含双引号的无效 Windows 路径")
				}
			}
			for _, userCommand := range other {
				if isManagedHookCommand(userCommand, Codex, preToolUse) {
					t.Errorf("误识别了用户命令 %q", userCommand)
				}
			}
		})
	}
}

func TestHookMergeForOS(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			first, updated, socket := "/旧 目录/开发'代理", "/新 目录/另一程序", "/旧 端点/daemon.sock"
			updatedSocket := "/新 端点/daemon.sock"
			if goos == "windows" {
				first, updated, socket = `C:\旧 目录\开发代理.exe`, `C:\新 目录\另一程序.exe`, `C:\旧 端点\daemon.addr`
				updatedSocket = `C:\新 端点\daemon.addr`
			}
			for _, test := range []struct {
				harness, key string
				merge        func(map[string]json.RawMessage, string, string, string) error
			}{
				{Codex, "hooks", mergeCodex}, {Antigravity, "vibe-coding-light", mergeAntigravity}, {ZCode, "hooks", mergeZCode},
			} {
				t.Run(test.harness, func(t *testing.T) {
					path := filepath.Join(t.TempDir(), "hooks.json")
					writeTestFile(t, path, `{"用户分组": {"enabled":false}, "`+test.key+`":{"PreToolUse":[{"matcher":"自定义","hooks":[{"type":"command","command":"user-command","custom":123}]}],"CustomEvent":[{"command":"keep-me"}]}}`)
					install := func(binary, endpoint string) string {
						t.Helper()
						if err := updateHooks(path, func(root map[string]json.RawMessage) error {
							return test.merge(root, goos, binary, endpoint)
						}); err != nil {
							t.Fatal(err)
						}
						return string(readTestFile(t, path))
					}
					old := install(first, socket)
					if !strings.Contains(old, "旧 目录") || !strings.Contains(old, "旧 端点") || install(first, socket) != old {
						t.Fatal("新增或重复安装失败")
					}
					next := install(updated, updatedSocket)
					if strings.Contains(next, "旧 目录") || strings.Contains(next, "旧 端点") || install(updated, updatedSocket) != next {
						t.Fatal("替换后仍有旧 Hook 或再次安装改变了文件")
					}
					var root map[string]json.RawMessage
					var events map[string]json.RawMessage
					var groups []matchedHooks
					decodeFile(t, []byte(next), &root)
					decodeFile(t, root[test.key], &events)
					decodeFile(t, events[preToolUse], &groups)
					if len(groups) != 2 || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Command != "user-command" ||
						len(groups[1].Hooks) != 1 || !strings.Contains(groups[1].Hooks[0].Command, updatedSocket) ||
						!strings.Contains(string(events[preToolUse]), `"custom": 123`) ||
						!strings.Contains(string(events["CustomEvent"]), "keep-me") || root["用户分组"] == nil {
						t.Fatalf("更新未保留用户 Hook 或产生重复条目：%s", next)
					}
					if test.harness == ZCode {
						defaultSocket := install(updated, "")
						if strings.Contains(defaultSocket, "--socket") || install(updated, "") != defaultSocket {
							t.Fatalf("省略默认端点后仍有旧命令或重复条目：%s", defaultSocket)
						}
						if restored := install(updated, updatedSocket); restored != next {
							t.Fatalf("恢复自定义端点后的配置有误：%s", restored)
						}
					}
				})
			}
		})
	}
}

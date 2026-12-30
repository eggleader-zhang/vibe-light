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
				want = `cmd.exe /d /c "C:\Program Files\O'Neill\vibe-agent.exe" hook --harness codex --event PreToolUse --socket "C:\Users\张 三\daemon.addr" --vibe-agent-managed`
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

func TestHookTimeoutByEvent(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		for _, tc := range []struct {
			harness, event string
			want           int
		}{
			{Codex, sessionEnd, 3},
			{Codex, stop, 5},
			{Claude, sessionEnd, 5},
			{Antigravity, stop, 5},
		} {
			hook, err := makeHook(goos, "vibe-agent", "", tc.harness, tc.event)
			if err != nil || hook.Timeout != tc.want {
				t.Errorf("%s %s %s 超时为 %d 秒，期望 %d 秒，错误 %v", goos, tc.harness, tc.event, hook.Timeout, tc.want, err)
			}
		}
	}
}

func TestWindowsHookCommand(t *testing.T) {
	const (
		binary  = `C:\Users\eggleader\AppData\Local\VibeLight\bin\vibe-agent.exe`
		spaced  = `C:\Users\John Doe\AppData\Local\VibeLight\bin\vibe-agent.exe`
		socket  = `D:/工作区/副本_1/daemon.addr`
		wrapped = `cmd.exe /d /c "` + spaced + `"`
	)
	for _, harness := range []string{Codex, Antigravity, Claude} {
		t.Run(harness, func(t *testing.T) {
			args := " hook --harness " + harness + " --event SessionStart"
			for _, test := range []struct{ binary, socket, want string }{
				{binary, "", binary + args},
				{binary, defaultSocketPath(), binary + args},
				{binary, socket, binary + args + " --socket " + socket},
				{spaced, defaultSocketPath(), wrapped + args},
				{spaced, socket, wrapped + args + ` --socket "` + socket + `"`},
				{binary, `D:\John Doe\daemon.addr`, `cmd.exe /d /c "` + binary + `"` + args + ` --socket "D:\John Doe\daemon.addr"`},
				{`C:\开发&测试\代理.exe`, "", `cmd.exe /d /c "C:\开发&测试\代理.exe"` + args},
			} {
				hook, err := makeHook("windows", test.binary, test.socket, harness, sessionStart)
				want := test.want + " --vibe-agent-managed"
				if err != nil || hook.Command != want || hook.Timeout != 5 || !isManagedHookCommand(hook.Command, harness, sessionStart) {
					t.Errorf("得到 %+v，期望命令 %q 且超时 5 秒，错误 %v", hook, want, err)
				}
			}
		})
	}
}

func TestWindowsBareHookPath(t *testing.T) {
	if windowsSafePath.MatchString("") || !windowsSafePath.MatchString(`C:\用户\代理_1.2/vibe-agent.exe`) {
		t.Fatal("未正确区分空路径与普通 Windows 路径")
	}
	for _, char := range " \t\r\n\u00a0\u3000\"'&|<>()^%!$#;,`{}[]~@=*?" {
		path := `C:\目录` + string(char) + `文件.exe`
		if windowsSafePath.MatchString(path) || isManagedHookCommand(path+" hook --harness codex --event Stop --vibe-agent-managed", Codex, stop) {
			t.Errorf("错误接受含 %q 的裸路径", char)
		}
	}
}

func TestManagedHookFlagOrder(t *testing.T) {
	for _, test := range []struct{ program, socket string }{
		{`C:\vibe-agent.exe`, `C:\daemon.addr`},
		{`cmd.exe /d /c "C:\Program Files\vibe-agent.exe"`, `"C:\用户 端点\daemon.addr"`},
		{`"C:\vibe-agent.exe"`, `"C:\daemon.addr"`},
		{`'/opt/vibe-agent'`, `'/tmp/custom.sock'`},
	} {
		command := test.program + " hook --harness claude --event Stop"
		socket := " --socket " + test.socket
		for _, suffix := range []string{managedHookFlag, managedHookFlag + socket, socket + managedHookFlag} {
			if !isManagedHookCommand(command+suffix, Claude, stop) {
				t.Errorf("未识别托管命令 %q", command+suffix)
			}
		}
		for _, suffix := range []string{socket, managedHookFlag + socket + managedHookFlag, socket + managedHookFlag + " && user-command"} {
			if isManagedHookCommand(command+suffix, Claude, stop) {
				t.Errorf("误识别用户命令 %q", command+suffix)
			}
		}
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
				{Codex, "hooks", mergeCodex}, {Antigravity, "vibe-coding-light", mergeAntigravity}, {Claude, "hooks", mergeClaude},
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
					if test.harness == Claude {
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

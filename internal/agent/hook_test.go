package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHookPayload(t *testing.T) {
	codex := readHook(HookOptions{Harness: Codex}, strings.NewReader(`{
		"session_id":"codex-1", "hook_event_name":"PermissionRequest", "cwd":"/workspace/红绿灯",
		"title":"调研\n标题", "detail":"调用 Bearer test-bearer 及 sk-test-secret，OPENAI_API_KEY=\"two words\"。继续",
		"tool_name":"exec_command", "tool_input":{"env":{"UNTRACKED":"不应进入详情"}}
	}`))
	if codex.SessionID != "codex-1" || codex.Name != permissionRequest || codex.Project != "红绿灯" ||
		codex.Title != "调研 标题" || codex.ToolName != "exec_command" || !codex.supported() {
		t.Fatalf("Codex 输入解析有误，得到 %+v", codex)
	}
	for _, secret := range []string{"test-bearer", "sk-test-secret", "two words", "不应进入详情"} {
		if strings.Contains(codex.Detail, secret) {
			t.Fatalf("敏感字段进入详情，得到 %q", codex.Detail)
		}
	}
	if strings.Count(codex.Detail, "[已脱敏]") != 3 || !strings.Contains(codex.Detail, "。继续") || codex.Detail != codex.clean().Detail {
		t.Fatalf("脱敏未保留周边文本或无法重复执行，得到 %q", codex.Detail)
	}
	anti := readHook(HookOptions{Harness: Antigravity, Event: preToolUse}, strings.NewReader(`{
		"conversationId":"conversation-1", "hookEventName":"PostToolUse", "workspacePaths":["/workspace/测温项目"],
		"toolCall":{"name":"ask_question"}, "title":"问题", "detail":"等待回答"
	}`))
	if anti.SessionID != "conversation-1" || anti.Name != preToolUse || anti.Project != "测温项目" ||
		anti.Title != "问题" || anti.Detail != "等待回答" || !anti.supported() {
		t.Fatalf("Antigravity 输入解析有误，得到 %+v", anti)
	}
	anti.ToolName = "run_command"
	if anti.supported() {
		t.Fatal("普通工具触发了 Antigravity 等待状态")
	}
}

func TestZCodeHookPayload(t *testing.T) {
	for _, payload := range []string{
		`{"session_id":"z","hook_event_name":"PreToolUse","tool_name":"Bash","cwd":"/workspace/红绿灯"}`,
		`{"sessionId":"z","hookEventName":"PreToolUse","toolName":"Bash","workspace":"/workspace/红绿灯/"}`,
		`{"conversationId":"z","event":"PreToolUse","toolCall":{"name":"Bash"},"workspace_path":"/workspace/红绿灯/"}`,
		`{"conversation_id":"z","event":"PreToolUse","toolName":"Bash","workspacePath":"C:\\工作区\\红绿灯\\"}`,
		`{"thread_id":"z","event":"PreToolUse","toolName":"Bash","workspacePaths":["/workspace/红绿灯","/workspace/第二个"]}`,
		`{"threadId":"z","event":"PreToolUse","toolName":"Bash","cwd":"/workspace/红绿灯"}`,
		`{"chat_id":"z","event":"PreToolUse","toolName":"Bash","project":"红绿灯","cwd":"/workspace/其他"}`,
		`{"session_id":" ","chatId":"z","event":"PreToolUse","toolName":"Bash","workspace":{},"workspacePath":"/workspace/红绿灯"}`,
	} {
		event := readHook(HookOptions{Harness: ZCode}, strings.NewReader(payload))
		if event.SessionID != "z" || event.Name != preToolUse || event.ToolName != "Bash" || event.Project != "红绿灯" || !event.supported() {
			t.Errorf("ZCode 输入 %s 解析有误，得到 %+v", payload, event)
		}
	}
	event := readHook(HookOptions{Harness: ZCode, Event: stop}, strings.NewReader(`{"sessionId":"z","event":"PreToolUse"}`))
	if event.Name != stop {
		t.Fatalf("显式事件名未优先使用，得到 %+v", event)
	}
}

func TestZCodeFallbackSessionID(t *testing.T) {
	read := func(harness, payload string) Event {
		return readHook(HookOptions{Harness: harness}, strings.NewReader(payload))
	}
	for _, test := range []struct{ start, finish, other string }{
		{
			`{"event":"SessionStart","cwd":"C:\\Work\\项目\\"}`,
			`{"event":"Stop","workspacePath":"c:/work/other/../项目//"}`,
			`{"event":"Stop","cwd":"D:\\Work\\项目"}`,
		},
		{
			`{"event":"SessionStart","workspace":"\\\\Server\\Share\\Repo\\"}`,
			`{"event":"Stop","workspacePaths":["//server/share/repo"]}`,
			`{"event":"Stop","workspace":"//server/other/repo"}`,
		},
		{
			`{"event":"SessionStart","cwd":"/development/./项目"}`,
			`{"event":"SessionEnd","project":"/development//项目/"}`,
			`{"event":"Stop","cwd":"/other/项目"}`,
		},
		{
			`{"event":"SessionStart","project":"  我的项目  "}`,
			`{"event":"Stop","project":"我的项目"}`,
			`{"event":"Stop","project":"第二个项目"}`,
		},
	} {
		start, finish, other := read(ZCode, test.start), read(ZCode, test.finish), read(ZCode, test.other)
		if !strings.HasPrefix(start.SessionID, "zcode-") || start.SessionID != finish.SessionID || start.SessionID == other.SessionID {
			t.Errorf("回退会话标识有误，得到 %+v、%+v、%+v", start, finish, other)
		}
	}
	for _, harness := range []string{Codex, Antigravity} {
		if event := read(harness, `{"cwd":"/development/项目"}`); event.SessionID != "" {
			t.Errorf("%s 生成了回退会话标识，得到 %+v", harness, event)
		}
	}
	if event := read(ZCode, `{"event":"Stop"}`); event.SessionID != "" {
		t.Errorf("缺少工作目录和项目时生成了回退会话标识，得到 %+v", event)
	}
}

func TestAntigravityStopPayload(t *testing.T) {
	for _, test := range []struct {
		name, field, want string
	}{
		{"后台任务", `,"fullyIdle":false`, "false"},
		{"完全空闲", `,"fullyIdle":true`, "true"},
		{"字段缺省", "", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := strings.NewReader(`{"conversationId":"a","hookEventName":"Stop"` + test.field + `}`)
			event := readHook(HookOptions{Harness: Antigravity}, input)
			if event.Name != stop || event.SessionID != "a" {
				t.Fatalf("Stop 输入解析有误，得到 %+v", event)
			}
			data, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			var forwarded struct {
				FullyIdle json.RawMessage `json:"fullyIdle"`
			}
			if err := json.Unmarshal(data, &forwarded); err != nil {
				t.Fatal(err)
			}
			if got := string(forwarded.FullyIdle); got != test.want {
				t.Fatalf("透传的 fullyIdle 为 %q，期望 %q", got, test.want)
			}
		})
	}
}

func TestHookOutputWithoutDaemon(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	for _, test := range []struct {
		harness, event, input, output string
	}{
		{Codex, preToolUse, `{}`, ""},
		{Codex, preToolUse, `{`, ""},
		{Codex, "", `{"session_id":"a","hook_event_name":"Stop"}`, ""},
		{ZCode, preToolUse, `{`, ""},
		{ZCode, "", `{"event":"PermissionRequest","workspace":"C:/Work/Project"}`, ""},
		{Antigravity, preToolUse, "", "{\"decision\":\"allow\"}\n"},
		{Antigravity, "", `{"conversationId":"a","hookEventName":"PreToolUse","toolCall":{"name":"ask_question"}}`, "{\"decision\":\"allow\"}\n"},
		{Antigravity, sessionEnd, `{"conversationId":"a"}`, "{}\n"},
		{Antigravity, postInvocation, `非法`, "{}\n"},
	} {
		var output bytes.Buffer
		RunHook(t.Context(), HookOptions{Harness: test.harness, Event: test.event, SocketPath: socket}, strings.NewReader(test.input), &output)
		if output.String() != test.output {
			t.Errorf("%s %s 输出 %q，期望 %q", test.harness, test.event, output.String(), test.output)
		}
	}
}

func TestHookDeadline(t *testing.T) {
	for _, test := range []struct{ harness, output string }{
		{Antigravity, "{\"decision\":\"allow\"}\n"}, {ZCode, ""},
	} {
		t.Run("慢输入/"+test.harness, func(t *testing.T) {
			input, writer := io.Pipe()
			defer input.Close()
			defer writer.Close()
			var output bytes.Buffer
			start := time.Now()
			RunHook(t.Context(), HookOptions{Harness: test.harness, Event: preToolUse}, input, &output)
			if elapsed := time.Since(start); elapsed > 400*time.Millisecond || elapsed < 200*time.Millisecond || output.String() != test.output {
				t.Fatalf("慢输入时耗时 %s，输出 %q", elapsed, output.String())
			}
		})
	}
	t.Run("慢连接", func(t *testing.T) {
		base, httpClient := startTestHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		}))
		client := &localClient{Client: httpClient, baseURL: base}
		start := time.Now()
		runHook(t.Context(), HookOptions{Harness: Codex, Event: stop}, strings.NewReader(`{"session_id":"slow"}`), io.Discard,
			func(ctx context.Context, event Event) { sendHook(ctx, client, event) })
		if elapsed := time.Since(start); elapsed > 400*time.Millisecond || elapsed < 200*time.Millisecond {
			t.Fatalf("慢连接时耗时 %s", elapsed)
		}
	})
}

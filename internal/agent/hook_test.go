package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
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
	t.Run("慢输入", func(t *testing.T) {
		input, writer := io.Pipe()
		defer input.Close()
		defer writer.Close()
		var output bytes.Buffer
		start := time.Now()
		RunHook(t.Context(), HookOptions{Harness: Antigravity, Event: preToolUse}, input, &output)
		if elapsed := time.Since(start); elapsed > 400*time.Millisecond || output.String() != "{\"decision\":\"allow\"}\n" {
			t.Fatalf("慢输入时耗时 %s，输出 %q", elapsed, output.String())
		}
	})
	t.Run("慢连接", func(t *testing.T) {
		socket := filepath.Join(t.TempDir(), "s")
		listener, err := net.Listen("unix", socket)
		client := localClient(socket)
		switch {
		case errors.Is(err, os.ErrPermission):
			_, client = startTestHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				<-r.Context().Done()
			}))
		case err != nil:
			t.Fatal(err)
		default:
			defer listener.Close()
		}
		start := time.Now()
		runHook(t.Context(), HookOptions{Harness: Codex, Event: stop}, strings.NewReader(`{"session_id":"slow"}`), io.Discard,
			func(ctx context.Context, event Event) { sendHook(ctx, client, event) })
		if elapsed := time.Since(start); elapsed > 400*time.Millisecond || elapsed < 200*time.Millisecond {
			t.Fatalf("慢连接时耗时 %s", elapsed)
		}
	})
}

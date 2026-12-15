package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"home-hub-cloud/agent/internal/model"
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

func TestHookPromptTitle(t *testing.T) {
	for _, harness := range []string{ZCode, Codex} {
		t.Run(harness, func(t *testing.T) {
			input := strings.NewReader(`{
				"session_id":"s","hook_event_name":"UserPromptSubmit",
				"prompt":" \r\n ## \n > - \n * \n > - ## *  排查\t中文　项目  sk-test-key 和 Bearer test-token  \r\n后续内容"
			}`)
			event := readHook(HookOptions{Harness: harness}, input)
			if event.Name != userPromptSubmit || event.SessionID != "s" || event.Title != "" ||
				event.FallbackTitle != "排查 中文 项目 [已脱敏] 和 Bearer [已脱敏]" || event.clean() != event {
				t.Fatal("首行摘要或重复脱敏有误")
			}
			data, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(data, []byte(`"fallbackTitle"`)) || bytes.Contains(data, []byte("后续内容")) ||
				bytes.Contains(data, []byte("test-key")) || bytes.Contains(data, []byte("test-token")) {
				t.Fatal("转发事件未保留兜底标题或包含原始提示内容")
			}
		})
	}
}

func TestHookTitleAliases(t *testing.T) {
	for _, test := range []struct{ fields, title, fallback string }{
		{`"title":"首选","session_title":"次选","prompt":"输入"`, "首选", ""},
		{`"title":{},"session_title":" 会话 ","sessionTitle":"次选"`, "会话", ""},
		{`"session_title":false,"sessionTitle":"会话","task_title":"任务"`, "会话", ""},
		{`"task_title":"任务","taskTitle":"次选","prompt":"输入"`, "任务", ""},
		{`"title":1,"task_title":[],"taskTitle":"任务"`, "任务", ""},
		{`"title":" ","prompt":"## 输入","user_prompt":"次选"`, "", "输入"},
		{`"prompt":[],"user_prompt":"* 输入","userPrompt":"次选"`, "", "输入"},
		{`"prompt":{},"user_prompt":null,"userPrompt":"- 输入"`, "", "输入"},
		{`"prompt":"#\n > - ","user_prompt":"## 输入\u2028下一行"`, "", "输入"},
		{`"prompt":"#\n > - \n * ","transcript_path":123,"transcriptPath":{}`, "", ""},
		{`"lastUserInput":"## 修复 AGY 标题\n补充说明"`, "", "修复 AGY 标题"},
		{`"last_user_input":"<USER_REQUEST>\n# 首行提问\n第二行\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n忽略\n</ADDITIONAL_METADATA>"`, "", "首行提问"},
		{`"lastUserInput":"<USER_REQUEST>\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n不应作为标题\n</ADDITIONAL_METADATA>"`, "", ""},
	} {
		input := strings.NewReader(`{"session_id":"s",` + test.fields + `}`)
		got := readHook(HookOptions{Harness: Codex, Event: userPromptSubmit}, input)
		if got.SessionID != "s" || got.Title != test.title || got.FallbackTitle != test.fallback {
			t.Errorf("标题别名 %s 的解析有误", test.fields)
		}
	}
}

func TestHookTitleLimit(t *testing.T) {
	prefix := strings.Repeat("界", model.MaxTitle-8)
	raw := prefix + " sk-test-credential 甲乙"
	want := prefix + " [已脱敏] 甲"
	got := Event{Title: raw, FallbackTitle: raw}.clean()
	if got.Title != want || got.FallbackTitle != want {
		t.Fatal("标题未在脱敏后按字符数截断")
	}
}

func TestHookTranscriptTitle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "会话.jsonl")
	input, err := json.Marshal(map[string]string{"session_id": "s", "hook_event_name": sessionStart, "transcript_path": path})
	if err != nil {
		t.Fatal(err)
	}
	const summary = `{"type":"summary","summary":"  会话摘要  "}`
	const firstUser = `{"role":"user","content":"## 首次提问\n第二行"}`
	for _, test := range []struct{ name, data, title, fallback string }{
		{"顶层摘要", summary, "会话摘要", ""},
		{"用户消息之后的显式标题", firstUser + "\n" + `{"type":"custom-title","title":"更名 sk-test-key"}`, "更名 [已脱敏]", "首次提问"},
		{"嵌套标题", `{"type":"session_meta","payload":{"title":{},"session_title":"会话标题"}}`, "会话标题", ""},
		{"嵌套记录", `{"type":"event_msg","payload":{"type":"session_title","sessionTitle":"更新标题"}}`, "更新标题", ""},
		{"顶层内容块", `{"role":"user","content":[{"type":"image","text":"忽略"},{"type":"text","text":"#"},{"type":"input_text","text":"> - 中文  输入\n下一行"}]}`, "", "中文 输入"},
		{"嵌套消息", `{"type":"user","message":{"content":[{"type":"text","text":"* 检查 Bearer test-token"}]}}`, "", "检查 Bearer [已脱敏]"},
		{"嵌套角色", `{"message":{"role":"user","content":"## 嵌套提问"}}`, "", "嵌套提问"},
		{"继承用户类型", `{"type":"user","payload":{"message":{"content":"- 交叉嵌套"}}}`, "", "交叉嵌套"},
		{"嵌套内容块", `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"排查问题"}]}}`, "", "排查问题"},
		{"嵌套用户消息", `{"payload":{"type":"user_message","message":"# 提问"}}`, "", "提问"},
		{"Antigravity 用户请求标签", `{"step_index":0,"source":"SYSTEM","type":"USER_INPUT","content":"系统注入忽略"}` + "\n" +
			`{"step_index":1,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"<USER_REQUEST>\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n忽略时间\n</ADDITIONAL_METADATA>"}` + "\n" +
			`{"step_index":2,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"<USER_REQUEST>\n排查 AGY 标题显示问题 sk-test-key\n第二行\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n时间\n</ADDITIONAL_METADATA>"}`, "", "排查 AGY 标题显示问题 [已脱敏]"},
		{"首条有效消息", `无效行
{"role":"assistant","content":"助手回复","title":"忽略"}
{"type":"user","content":" > - "}
{"type":"user_message","content":"- 首条有效内容"}
{"role":"user","content":"继续"}`, "", "首条有效内容"},
		{"损坏文件", "无效 JSON\n{\"type\":", "", ""},
		{"恰好达到读取上限的单行", strings.Repeat(" ", (64<<10)-len(summary)) + summary, "会话摘要", ""},
		{"忽略上限外的记录", strings.Repeat("x", 64<<10) + "\n" + summary, "", ""},
		{"保留超长行前的消息", firstUser + "\n" + strings.Repeat(" ", 64<<10) + summary, "", "首次提问"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(test.data), 0600); err != nil {
				t.Fatal(err)
			}
			for _, harness := range []string{Codex, ZCode} {
				got := readHook(HookOptions{Harness: harness}, bytes.NewReader(input))
				if got.SessionID != "s" || got.Name != sessionStart || got.Title != test.title || got.FallbackTitle != test.fallback {
					t.Errorf("%s 从会话记录提取标题有误", harness)
				}
			}
		})
	}
}

func TestHookTranscriptPriority(t *testing.T) {
	path := filepath.Join(t.TempDir(), "会话.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"session_meta","payload":{"title":"记录标题"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ title, prompt, wantTitle, wantFallback string }{
		{"显式标题", "输入", "显式标题", ""},
		{"", "## 输入", "", "输入"},
		{"", "", "记录标题", ""},
	} {
		data, err := json.Marshal(map[string]any{
			"session_id": "s", "title": test.title, "prompt": test.prompt, "transcript_path": false, "transcriptPath": path,
		})
		if err != nil {
			t.Fatal(err)
		}
		got := readHook(HookOptions{Harness: Codex, Event: sessionStart}, bytes.NewReader(data))
		if got.Title != test.wantTitle || got.FallbackTitle != test.wantFallback {
			t.Errorf("标题优先级有误，得到 %q 和 %q", got.Title, got.FallbackTitle)
		}
	}
	t.Run("Antigravity 优先从会话记录提取首轮主题并用 lastUserInput 兜底", func(t *testing.T) {
		transcript := filepath.Join(t.TempDir(), "transcript.jsonl")
		content := `{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"<USER_REQUEST>\n第一轮排查主题\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\n忽略\n</ADDITIONAL_METADATA>"}`
		if err := os.WriteFile(transcript, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		withTranscript, err := json.Marshal(map[string]any{
			"conversationId": "agy-1",
			"hookEventName":  postToolUse,
			"workspacePaths": []string{"/workspace/esp32-s3-touch-amoled-2.16"},
			"transcriptPath": transcript,
			"lastUserInput":  "继续",
		})
		if err != nil {
			t.Fatal(err)
		}
		got := readHook(HookOptions{Harness: Antigravity, Event: postToolUse}, bytes.NewReader(withTranscript))
		if got.SessionID != "agy-1" || got.Project != "esp32-s3-touch-amoled-2.16" || got.Title != "" || got.FallbackTitle != "第一轮排查主题" {
			t.Fatalf("有会话记录时未保留首轮主题：%+v", got)
		}
		withoutTranscript, err := json.Marshal(map[string]any{
			"conversationId": "agy-2",
			"hookEventName":  preInvocation,
			"workspacePaths": []string{"/workspace/esp32-s3-touch-amoled-2.16"},
			"transcriptPath": filepath.Join(t.TempDir(), "missing.jsonl"),
			"lastUserInput":  "直接提问的标题",
		})
		if err != nil {
			t.Fatal(err)
		}
		got = readHook(HookOptions{Harness: Antigravity, Event: preInvocation}, bytes.NewReader(withoutTranscript))
		if got.SessionID != "agy-2" || got.Title != "" || got.FallbackTitle != "直接提问的标题" {
			t.Fatalf("缺少会话记录时未回退到 lastUserInput：%+v", got)
		}
	})
}

func TestHookUnavailableTranscript(t *testing.T) {
	dir := t.TempDir()
	for _, path := range []string{filepath.Join(dir, "不存在.jsonl"), dir, os.DevNull} {
		data, err := json.Marshal(map[string]string{"session_id": "s", "transcript_path": path})
		if err != nil {
			t.Fatal(err)
		}
		forwarded := make(chan Event, 1)
		runHook(t.Context(), HookOptions{Harness: Codex, Event: sessionStart}, bytes.NewReader(data), io.Discard,
			func(_ context.Context, event Event) { forwarded <- event })
		select {
		case event := <-forwarded:
			if event.SessionID != "s" || event.Name != sessionStart || event.Title != "" || event.FallbackTitle != "" {
				t.Error("会话记录不可用时转发的事件有误")
			}
		default:
			t.Error("会话记录不可用时没有转发事件")
		}
	}
}

func TestHookBOMAndWorkingDirectory(t *testing.T) {
	input := "\xef\xbb\xbf" + `{"session_id":"s","hook_event_name":"Stop","cwd":"/工作区/主目录","working_directory":"/其他"}`
	got := readHook(HookOptions{Harness: Codex}, strings.NewReader(input))
	if got.SessionID != "s" || got.Name != stop || got.Project != "主目录" {
		t.Fatalf("带 BOM 的输入解析或目录优先级有误：%+v", got)
	}
	opts := HookOptions{Harness: ZCode, Event: sessionStart}
	want := readHook(opts, strings.NewReader(`{"cwd":"C:\\工作区\\项目"}`))
	for _, key := range []string{"working_directory", "workingDirectory", "root", "project_dir", "projectDir"} {
		got := readHook(opts, strings.NewReader(`{"`+key+`":"C:\\工作区\\项目"}`))
		if got.Project != "项目" || got.SessionID == "" || got.SessionID != want.SessionID {
			t.Errorf("工作目录别名 %s 解析有误：%+v", key, got)
		}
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
}

func TestZCodeWorkingDirectoryFallback(t *testing.T) {
	t.Chdir(t.TempDir())
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]string{"cwd": cwd})
	if err != nil {
		t.Fatal(err)
	}
	opts := HookOptions{Harness: ZCode, Event: sessionStart}
	want := readHook(opts, bytes.NewReader(data))
	if want.Project != filepath.Base(cwd) || !strings.HasPrefix(want.SessionID, "zcode-") {
		t.Fatalf("工作目录未生成项目及会话标识：%+v", want)
	}
	for _, input := range []string{"", "非 JSON", "null", `{}`, `{"session_id":"残留","cwd":123}`} {
		if got := readHook(opts, strings.NewReader(input)); got != want {
			t.Errorf("输入 %q 未按工作目录回退：%+v", input, got)
		}
		forwarded := make(chan Event, 1)
		runHook(t.Context(), opts, strings.NewReader(input), io.Discard, func(_ context.Context, e Event) {
			forwarded <- e
		})
		select {
		case got := <-forwarded:
			if got != want {
				t.Errorf("输入 %q 转发事件有误：%+v", input, got)
			}
		default:
			t.Errorf("输入 %q 未转发事件", input)
		}
	}
	end := readHook(HookOptions{Harness: ZCode}, strings.NewReader(`{"event":"Stop"}`))
	if end.Name != stop || end.SessionID != want.SessionID || end.Project != want.Project {
		t.Errorf("同一工作目录的结束事件未关联到原会话：%+v", end)
	}
	for _, harness := range []string{Codex, Antigravity, DSH} {
		if got := readHook(HookOptions{Harness: harness, Event: stop}, strings.NewReader("非 JSON")); got.SessionID != "" || got.Project != "" {
			t.Errorf("%s 不应使用工作目录回退：%+v", harness, got)
		}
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
	const minWait, maxWait = 1400 * time.Millisecond, 2 * time.Second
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
			if elapsed := time.Since(start); elapsed > maxWait || elapsed < minWait || output.String() != test.output {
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
		if elapsed := time.Since(start); elapsed > maxWait || elapsed < minWait {
			t.Fatalf("慢连接时耗时 %s", elapsed)
		}
	})
}

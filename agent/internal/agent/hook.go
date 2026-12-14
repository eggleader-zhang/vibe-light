package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"home-hub-cloud/agent/internal/model"
)

const (
	Codex       = "codex"
	Antigravity = "antigravity"
	ZCode       = "zcode"
	DSH         = "dsh"

	sessionStart       = "SessionStart"
	preToolUse         = "PreToolUse"
	postToolUse        = "PostToolUse"
	postToolUseFailure = "PostToolUseFailure"
	userPromptSubmit   = "UserPromptSubmit"
	permissionRequest  = "PermissionRequest"
	stop               = "Stop"
	sessionEnd         = "SessionEnd"
	preInvocation      = "PreInvocation"
	postInvocation     = "PostInvocation"
	askQuestion        = "ask_question"

	hookTimeout = 1500 * time.Millisecond
	hookLimit   = 1 << 20
	eventLimit  = 16 << 10
)

type Event struct {
	Harness   string `json:"harness"`
	SessionID string `json:"sessionId"`
	Name      string `json:"event"`
	Project   string `json:"project"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	ToolName  string `json:"toolName"`
	FullyIdle *bool  `json:"fullyIdle,omitempty"`
}

type HookOptions struct {
	Harness    string
	Event      string
	SocketPath string
	ConfigPath string
}

type hookPayload struct {
	SessionID           string          `json:"session_id"`
	CamelSessionID      string          `json:"sessionId"`
	ConversationID      string          `json:"conversationId"`
	SnakeConversationID json.RawMessage `json:"conversation_id"`
	ThreadID            json.RawMessage `json:"thread_id"`
	CamelThreadID       json.RawMessage `json:"threadId"`
	ChatID              json.RawMessage `json:"chat_id"`
	CamelChatID         json.RawMessage `json:"chatId"`
	Name                string          `json:"hook_event_name"`
	CamelName           string          `json:"hookEventName"`
	Event               json.RawMessage `json:"event"`
	CWD                 string          `json:"cwd"`
	WorkingDir          json.RawMessage `json:"working_directory"`
	CamelWorkingDir     json.RawMessage `json:"workingDirectory"`
	Workspace           json.RawMessage `json:"workspace"`
	WorkspacePath       json.RawMessage `json:"workspace_path"`
	CamelWorkspacePath  json.RawMessage `json:"workspacePath"`
	WorkspacePaths      []string        `json:"workspacePaths"`
	ProjectDir          json.RawMessage `json:"project_dir"`
	CamelProjectDir     json.RawMessage `json:"projectDir"`
	Root                json.RawMessage `json:"root"`
	Project             string          `json:"project"`
	Title               string          `json:"title"`
	Detail              string          `json:"detail"`
	FullyIdle           *bool           `json:"fullyIdle"`
	ToolName            string          `json:"tool_name"`
	CamelToolName       string          `json:"toolName"`
	ToolCall            struct {
		Name string `json:"name"`
	} `json:"toolCall"`
}

func RunHook(parent context.Context, options HookOptions, input io.Reader, output io.Writer) {
	runHook(parent, options, input, output, func(ctx context.Context, event Event) {
		socket, err := ResolveSocket(options.ConfigPath, options.SocketPath)
		if err != nil {
			return
		}
		if client, err := openLocalClient(socket); err == nil {
			sendHook(ctx, client, event)
		}
	})
}

// runHook 将读取输入、解析配置和本地请求限制在同一个时间预算内。
func runHook(parent context.Context, options HookOptions, input io.Reader, output io.Writer, forward func(context.Context, Event)) {
	switch options.Harness {
	case Codex, Antigravity, ZCode, DSH:
	default:
		return
	}
	ctx, cancel := context.WithTimeout(parent, hookTimeout)
	defer cancel()
	ready := make(chan Event, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		event := readHook(options, input)
		ready <- event
		if event.SessionID != "" && event.supported() && ctx.Err() == nil {
			forward(ctx, event)
		}
	}()

	event := Event{Name: options.Event}
	select {
	case event = <-ready:
	case <-ctx.Done():
		select {
		case event = <-ready:
		default:
		}
	}
	if options.Harness == Antigravity {
		if event.Name == preToolUse {
			_, _ = fmt.Fprintln(output, `{"decision":"allow"}`)
		} else {
			_, _ = fmt.Fprintln(output, `{}`)
		}
	}
	select {
	case <-finished:
	case <-ctx.Done():
	}
}

func sendHook(ctx context.Context, client *localClient, event Event) {
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	request, err := client.newRequest(ctx, http.MethodPost, "/events", bytes.NewReader(data))
	if err != nil {
		return
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err == nil {
		response.Body.Close()
	}
}

func readHook(options HookOptions, input io.Reader) Event {
	event := Event{Harness: options.Harness, Name: options.Event}
	if input == nil {
		input = strings.NewReader("")
	}
	data, err := io.ReadAll(io.LimitReader(input, hookLimit+1))
	if len(data) > hookLimit {
		return event
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var payload hookPayload
	if err != nil || json.Unmarshal(data, &payload) != nil {
		if event.Harness != ZCode {
			return event
		}
		// ZCode 可能只通过命令行传入事件名，不使用解码失败时残留的字段。
		payload = hookPayload{}
	}
	if event.Name == "" {
		event.Name = firstText(payload.Name, payload.CamelName, firstHookString(payload.Event))
	}
	event.SessionID = firstText(payload.SessionID, payload.CamelSessionID, payload.ConversationID,
		firstHookString(payload.SnakeConversationID, payload.ThreadID, payload.CamelThreadID, payload.ChatID, payload.CamelChatID))
	cwd := firstText(payload.CWD,
		firstHookString(payload.WorkingDir, payload.CamelWorkingDir, payload.Workspace, payload.WorkspacePath, payload.CamelWorkspacePath),
		firstText(payload.WorkspacePaths...),
		firstHookString(payload.ProjectDir, payload.CamelProjectDir, payload.Root))
	event.Project = payload.Project
	if event.Harness == ZCode {
		// 优先沿用宿主提供的项目，缺少定位信息时用进程工作目录关联同一会话。
		cwd = firstText(cwd, event.Project)
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		base, location := zcodeLocation(cwd)
		event.Project = firstText(event.Project, base)
		if event.SessionID == "" && location != "" {
			sum := sha256.Sum256([]byte(location))
			event.SessionID = fmt.Sprintf("%s-%x", ZCode, sum[:8])
		}
	} else if event.Project == "" && event.Harness == DSH {
		event.Project, _ = zcodeLocation(cwd)
	} else if event.Project == "" && cwd != "" {
		event.Project = filepath.Base(cwd)
	}
	event.Title = payload.Title
	event.Detail = payload.Detail
	event.FullyIdle = payload.FullyIdle
	event.ToolName = firstText(payload.ToolName, payload.CamelToolName, payload.ToolCall.Name)
	return event.clean()
}

// firstHookString 跳过类型不同的别名，避免丢弃包含有效字段的事件。
func firstHookString(values ...json.RawMessage) string {
	for _, value := range values {
		if len(value) == 0 || value[0] != '"' {
			continue
		}
		var text string
		if err := json.Unmarshal(value, &text); err == nil && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// zcodeLocation 归一化工作目录，同时为显示保留目录名的大小写。
func zcodeLocation(value string) (base, location string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", ""
	}
	drive := len(value) >= 2 && value[1] == ':' && strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", rune(value[0]))
	unc := strings.HasPrefix(value, `\\`) || strings.HasPrefix(value, "//") && !strings.HasPrefix(value, "///")
	windows := runtime.GOOS == "windows" || drive || unc || !strings.HasPrefix(value, "/") && strings.Contains(value, `\`)
	if windows {
		value = strings.ReplaceAll(value, `\`, "/")
	}
	switch {
	case drive:
		if len(value) > 2 {
			value = value[:2] + path.Clean(value[2:])
		}
	case unc:
		server, rest, _ := strings.Cut(strings.TrimLeft(value, "/"), "/")
		share, tail, _ := strings.Cut(strings.TrimLeft(rest, "/"), "/")
		value = "//" + server + "/" + share + strings.TrimSuffix(path.Clean("/"+tail), "/")
	default:
		value = path.Clean(value)
	}
	base = path.Base(value)
	if windows {
		value = strings.ToLower(value)
	}
	return base, value
}

func firstText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func (e Event) supported() bool {
	switch e.Harness {
	case Codex, ZCode, DSH:
		switch e.Name {
		case sessionStart, preToolUse, postToolUse, userPromptSubmit, permissionRequest, stop, sessionEnd:
			return true
		case postToolUseFailure:
			return e.Harness != Codex
		}
	case Antigravity:
		switch e.Name {
		case preToolUse:
			return e.ToolName == askQuestion || e.ToolName == ""
		case sessionStart, preInvocation, postToolUse, postInvocation, stop, sessionEnd:
			return true
		}
	}
	return false
}

func (e Event) clean() Event {
	e.SessionID = model.CleanText(e.SessionID, model.MaxSessionID)
	e.Project = redact(e.Project, model.MaxProject)
	e.Title = redact(e.Title, model.MaxTitle)
	e.Detail = redact(e.Detail, model.MaxDetail)
	e.ToolName = redact(e.ToolName, model.MaxDetail)
	return e
}

var (
	bearerSecret   = regexp.MustCompile(`(?i)\bBearer +[a-z0-9._~+/%=-]+`)
	apiSecret      = regexp.MustCompile(`(?i)\bsk-[a-z0-9_-]+`)
	assignedSecret = regexp.MustCompile(`(?i)(\b[a-z0-9_-]*(?:secret|token|password|passwd|` +
		`api[_-]?key|(?:private|access)[_-]?key)[a-z0-9_-]*["']? *[:=] *)(\[已脱敏\]|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^ "',;\]}，。；]+)`)
)

func redact(text string, limit int) string {
	text = model.CleanText(text, 0)
	text = bearerSecret.ReplaceAllString(text, "Bearer [已脱敏]")
	text = assignedSecret.ReplaceAllString(text, "${1}[已脱敏]")
	text = apiSecret.ReplaceAllString(text, "[已脱敏]")
	return model.CleanText(text, limit)
}

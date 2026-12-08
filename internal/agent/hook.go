package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"time"

	"home-hub-cloud/internal/model"
)

const (
	Codex       = "codex"
	Antigravity = "antigravity"

	sessionStart      = "SessionStart"
	preToolUse        = "PreToolUse"
	postToolUse       = "PostToolUse"
	userPromptSubmit  = "UserPromptSubmit"
	permissionRequest = "PermissionRequest"
	stop              = "Stop"
	sessionEnd        = "SessionEnd"
	preInvocation     = "PreInvocation"
	postInvocation    = "PostInvocation"
	askQuestion       = "ask_question"

	hookTimeout = 250 * time.Millisecond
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
	SessionID      string   `json:"session_id"`
	CamelSessionID string   `json:"sessionId"`
	ConversationID string   `json:"conversationId"`
	Name           string   `json:"hook_event_name"`
	CamelName      string   `json:"hookEventName"`
	CWD            string   `json:"cwd"`
	WorkspacePaths []string `json:"workspacePaths"`
	Project        string   `json:"project"`
	Title          string   `json:"title"`
	Detail         string   `json:"detail"`
	FullyIdle      *bool    `json:"fullyIdle"`
	ToolName       string   `json:"tool_name"`
	CamelToolName  string   `json:"toolName"`
	ToolCall       struct {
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
	if options.Harness != Codex && options.Harness != Antigravity {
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
	data, err := io.ReadAll(io.LimitReader(input, hookLimit+1))
	if err != nil || len(data) > hookLimit {
		return event
	}
	var payload *hookPayload
	if err := json.Unmarshal(data, &payload); err != nil || payload == nil {
		return event
	}
	if event.Name == "" {
		event.Name = firstText(payload.Name, payload.CamelName)
	}
	event.SessionID = firstText(payload.SessionID, payload.CamelSessionID, payload.ConversationID)
	event.Project = payload.Project
	if event.Project == "" {
		cwd := payload.CWD
		if cwd == "" && len(payload.WorkspacePaths) > 0 {
			cwd = payload.WorkspacePaths[0]
		}
		if cwd != "" {
			event.Project = filepath.Base(cwd)
		}
	}
	event.Title = payload.Title
	event.Detail = payload.Detail
	event.FullyIdle = payload.FullyIdle
	event.ToolName = firstText(payload.ToolName, payload.CamelToolName, payload.ToolCall.Name)
	return event.clean()
}

func firstText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (e Event) supported() bool {
	switch e.Harness {
	case Codex:
		switch e.Name {
		case sessionStart, preToolUse, postToolUse, userPromptSubmit, permissionRequest, stop, sessionEnd:
			return true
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

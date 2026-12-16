package agent

import (
	"bytes"
	"context"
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
	Claude      = "claude"
	DSH         = "dsh"

	sessionStart       = "SessionStart"
	preToolUse         = "PreToolUse"
	postToolUse        = "PostToolUse"
	postToolUseFailure = "PostToolUseFailure"
	userPromptSubmit   = "UserPromptSubmit"
	permissionRequest  = "PermissionRequest"
	notification       = "Notification"
	stop               = "Stop"
	sessionEnd         = "SessionEnd"
	preInvocation      = "PreInvocation"
	postInvocation     = "PostInvocation"
	askQuestion        = "ask_question"
	askUserQuestion    = "AskUserQuestion"
	elicitationDialog  = "elicitation_dialog"

	hookTimeout       = 1500 * time.Millisecond
	transcriptTimeout = 150 * time.Millisecond
	hookLimit         = 1 << 20
	eventLimit        = 16 << 10
	transcriptLimit   = 64 << 10
)

type Event struct {
	Harness          string `json:"harness"`
	SessionID        string `json:"sessionId"`
	Name             string `json:"event"`
	Project          string `json:"project"`
	Title            string `json:"title"`
	FallbackTitle    string `json:"fallbackTitle,omitempty"`
	Detail           string `json:"detail"`
	ToolName         string `json:"toolName"`
	NotificationType string `json:"notificationType,omitempty"`
	FullyIdle        *bool  `json:"fullyIdle,omitempty"`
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
	Title               json.RawMessage `json:"title"`
	SessionTitle        json.RawMessage `json:"session_title"`
	CamelSessionTitle   json.RawMessage `json:"sessionTitle"`
	TaskTitle           json.RawMessage `json:"task_title"`
	CamelTaskTitle      json.RawMessage `json:"taskTitle"`
	Prompt              json.RawMessage `json:"prompt"`
	UserPrompt          json.RawMessage `json:"user_prompt"`
	CamelUserPrompt     json.RawMessage `json:"userPrompt"`
	LastUserInput       json.RawMessage `json:"last_user_input"`
	CamelLastUserInput  json.RawMessage `json:"lastUserInput"`
	TranscriptPath      json.RawMessage `json:"transcript_path"`
	CamelTranscriptPath json.RawMessage `json:"transcriptPath"`
	Detail              string          `json:"detail"`
	FullyIdle           *bool           `json:"fullyIdle"`
	ToolName            string          `json:"tool_name"`
	CamelToolName       string          `json:"toolName"`
	ToolCall            struct {
		Name string `json:"name"`
	} `json:"toolCall"`

	NotificationType      string          `json:"notification_type"`
	CamelNotificationType string          `json:"notificationType"`
	Message               json.RawMessage `json:"message"`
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
	case Codex, Antigravity, Claude, DSH:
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
		return event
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
	if event.Project == "" && (event.Harness == DSH || event.Harness == Claude) {
		event.Project, _ = normalizeLocation(cwd)
	} else if event.Project == "" && cwd != "" {
		event.Project = filepath.Base(cwd)
	}
	event.Title = firstHookString(payload.Title, payload.SessionTitle, payload.CamelSessionTitle, payload.TaskTitle, payload.CamelTaskTitle)
	if event.Title == "" {
		for _, prompt := range []json.RawMessage{payload.Prompt, payload.UserPrompt, payload.CamelUserPrompt} {
			event.FallbackTitle = extractSummaryTitle(firstHookString(prompt))
			if event.FallbackTitle != "" {
				break
			}
		}
	}
	if event.Title == "" && event.FallbackTitle == "" {
		if path := firstHookString(payload.TranscriptPath, payload.CamelTranscriptPath); path != "" {
			event.Title, event.FallbackTitle = readTranscriptTitle(path)
		}
	}
	if event.Title == "" && event.FallbackTitle == "" {
		// lastUserInput 通常代表最近一次提问，优先从会话记录取首轮主题后再用它兜底。
		for _, prompt := range []json.RawMessage{payload.LastUserInput, payload.CamelLastUserInput} {
			event.FallbackTitle = extractSummaryTitle(firstHookString(prompt))
			if event.FallbackTitle != "" {
				break
			}
		}
	}
	event.Detail = payload.Detail
	event.NotificationType = firstText(payload.NotificationType, payload.CamelNotificationType)
	if event.Detail == "" && event.Name == notification {
		event.Detail = firstHookString(payload.Message)
	}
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

// unwrapUserRequest 提取 Antigravity 等宿主用 <USER_REQUEST> 包裹的正文，避免把标签或元数据当成标题。
func unwrapUserRequest(raw string) string {
	trimmed := strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF"))
	const openTag, closeTag = "<USER_REQUEST>", "</USER_REQUEST>"
	if !strings.HasPrefix(trimmed, openTag) {
		return raw
	}
	body := trimmed[len(openTag):]
	if before, _, ok := strings.Cut(body, closeTag); ok {
		return before
	}
	if before, _, ok := strings.Cut(body, "<ADDITIONAL_METADATA>"); ok {
		return before
	}
	return body
}

// extractSummaryTitle 跳过空行和只有 Markdown 标记的行，保留首行正文。
func extractSummaryTitle(raw string) string {
	raw = unwrapUserRequest(raw)
	lines := strings.FieldsFuncSeq(raw, func(r rune) bool {
		return r == '\r' || r == '\n' || r == '\u2028' || r == '\u2029'
	})
	for line := range lines {
		line = strings.TrimLeft(model.CleanText(line, 0), "#> ")
		for strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
			line = strings.TrimLeft(line[2:], "#> ")
		}
		if line != "" && line != "-" && line != "*" {
			return line
		}
	}
	return ""
}

type transcriptRecord struct {
	Type              string          `json:"type"`
	Source            string          `json:"source"`
	Role              string          `json:"role"`
	Title             json.RawMessage `json:"title"`
	SessionTitle      json.RawMessage `json:"session_title"`
	CamelSessionTitle json.RawMessage `json:"sessionTitle"`
	CustomTitle       json.RawMessage `json:"customTitle"`
	Summary           json.RawMessage `json:"summary"`
	Content           json.RawMessage `json:"content"`
	Message           json.RawMessage `json:"message"`
}

func (r transcriptRecord) isTitle() bool {
	switch r.Type {
	case "summary", "title", "custom-title", "session_title", "session_meta":
		return true
	}
	return false
}

func (r transcriptRecord) title() string {
	return firstHookString(r.Title, r.SessionTitle, r.CamelSessionTitle, r.CustomTitle, r.Summary)
}

func (r transcriptRecord) isUser(parentUser bool) bool {
	if r.Role != "" {
		return r.Role == "user"
	}
	if r.Type == "USER_INPUT" {
		return r.Source == "" || r.Source == "USER_EXPLICIT"
	}
	return parentUser || r.Type == "user" || r.Type == "user_message"
}

func (r transcriptRecord) userTitle(parentUser bool) string {
	user := r.isUser(parentUser)
	if user {
		if title := transcriptContentTitle(r.Content); title != "" {
			return title
		}
		if text := firstHookString(r.Message); text != "" {
			return extractSummaryTitle(text)
		}
	}
	var message transcriptRecord
	if len(r.Message) != 0 && json.Unmarshal(r.Message, &message) == nil && message.isUser(user) {
		return transcriptContentTitle(message.Content)
	}
	return ""
}

func transcriptContentTitle(content json.RawMessage) string {
	if len(content) == 0 || content[0] != '[' {
		return extractSummaryTitle(firstHookString(content))
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	for _, block := range blocks {
		if block.Type == "text" || block.Type == "input_text" {
			if title := extractSummaryTitle(block.Text); title != "" {
				return title
			}
		}
	}
	return ""
}

func readTranscriptPrefix(path string) []byte {
	// 打开前排除管道等特殊文件，避免等待写入端。打开后再核对文件类型。
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	if opened, err := file.Stat(); err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(file, transcriptLimit))
	if err != nil {
		return nil
	}
	return bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
}

func readTranscriptTitle(path string) (explicitTitle, fallbackTitle string) {
	// 挂载盘响应缓慢时跳过标题，给本地上报留出时间。
	ready := make(chan []byte, 1)
	go func() { ready <- readTranscriptPrefix(path) }()
	var data []byte
	select {
	case data = <-ready:
	case <-time.After(transcriptTimeout):
		return "", ""
	}
	for line := range bytes.Lines(data) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var record struct {
			transcriptRecord
			Payload transcriptRecord `json:"payload"`
		}
		if json.Unmarshal(line, &record) != nil {
			continue
		}
		payload := record.Payload
		if record.isTitle() || payload.isTitle() {
			explicitTitle = firstText(record.title(), payload.title())
			if explicitTitle != "" {
				return strings.TrimSpace(explicitTitle), fallbackTitle
			}
		}
		// 首条有效用户消息只作兜底，后面仍可能出现显式标题。
		if fallbackTitle == "" {
			fallbackTitle = record.userTitle(false)
			if fallbackTitle == "" {
				fallbackTitle = payload.userTitle(record.isUser(false))
			}
		}
	}
	return "", fallbackTitle
}

// normalizeLocation 归一化工作目录，同时为显示保留目录名的大小写。
func normalizeLocation(value string) (base, location string) {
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
	case Codex, Claude, DSH:
		switch e.Name {
		case sessionStart, preToolUse, postToolUse, userPromptSubmit, permissionRequest, stop, sessionEnd:
			return true
		case postToolUseFailure:
			return e.Harness != Codex
		case notification:
			switch e.NotificationType {
			case "", elicitationDialog, "permission_prompt", "agent_needs_input":
				return e.Harness == Claude
			}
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
	e.FallbackTitle = redact(e.FallbackTitle, model.MaxTitle)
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

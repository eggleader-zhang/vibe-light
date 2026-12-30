package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	codexMarker     = " # 由 vibe-agent 管理"
	managedHookFlag = " --vibe-agent-managed"
	posixQuotedPath = `'(?:[^']|'\\'')*'`

	windowsCmdPrefix  = "cmd.exe /d /c "
	windowsBarePath   = `[\pL\pM\pN\p{So}._:/\\-]+`
	windowsQuotedPath = `"[^"\x00-\x1f]+"`
	windowsSocketPath = `(?:` + windowsBarePath + `|` + windowsQuotedPath + `)`
)

var (
	codexHookEvents  = []string{sessionStart, preToolUse, postToolUse, permissionRequest, userPromptSubmit, stop, sessionEnd}
	claudeHookEvents = []string{sessionStart, userPromptSubmit, preToolUse, permissionRequest, postToolUse, postToolUseFailure, stop, sessionEnd, notification}

	// 裸路径只允许普通文件名字符，生成与识别共用同一份规则。
	windowsSafePath    = regexp.MustCompile(`^` + windowsBarePath + `$`)
	windowsManagedHook = regexp.MustCompile(`^(?:` + windowsBarePath + `|(?:` + regexp.QuoteMeta(windowsCmdPrefix) + `)?` + windowsQuotedPath + `)` +
		` hook --harness (codex|antigravity|claude) --event ([A-Za-z]+)` + managedHookSuffix(windowsSocketPath))
	posixCodexHook    = regexp.MustCompile(`^` + posixQuotedPath + ` hook --harness codex --event ([A-Za-z]+)(?: --socket ` + posixQuotedPath + `)?` + codexMarker + `$`)
	posixClaudeHook   = regexp.MustCompile(`^` + posixQuotedPath + ` hook --harness claude --event ([A-Za-z]+)` + managedHookSuffix(posixQuotedPath))
	legacyAntigravity = regexp.MustCompile(`^` + posixQuotedPath + ` hook --harness antigravity --event ([A-Za-z]+)(?: --socket ` + posixQuotedPath + `)?$`)
	legacyCodexHook   = regexp.MustCompile(`^(?:vibe-agent|[^\s'";&|<>()$\x60]+/vibe-agent|'(?:[^']*/)?vibe-agent'|"(?:[^"$\x60]*/)?vibe-agent")` +
		`[ \t]+hook[ \t]+--harness[ \t]+codex(?:[ \t]+--event[ \t]+([A-Za-z]+))?(?:[ \t]+--socket[ \t]+` + posixQuotedPath + `)?$`)
)

type InstallOptions struct {
	EnableCodexFeature bool
	JSON               bool
	Codex              bool
	Antigravity        bool
	Claude             bool
	CodexDir           string
	GeminiDir          string
	ClaudeDir          string
	Binary             string
	SocketPath         string
	ConfigPath         string
}

type commandHook struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

type matchedHooks struct {
	Matcher string        `json:"matcher,omitempty"`
	Hooks   []commandHook `json:"hooks"`
}

func binaryPath(explicit string) (string, error) {
	if explicit == "" {
		current, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("无法确定 vibe-agent 的可执行路径：%w", err)
		}
		explicit = current
	}
	return filepath.Abs(explicit)
}

func makeHook(goos, binary, socket, harness, event string) (commandHook, error) {
	command, err := buildHookCommandForOS(goos, binary, socket, harness, event)
	timeout := 5
	if harness == Codex && event == sessionEnd {
		// Codex 限制 SessionEnd 最多 3 秒，超出时会在加载 Hook 时警告。
		timeout = 3
	}
	return commandHook{Type: "command", Command: command, Timeout: timeout}, err
}

func buildHookCommandForOS(goos, binary, socket, harness, event string) (string, error) {
	args := " hook --harness " + harness + " --event " + event
	if goos == "windows" {
		// 所有 Windows 宿主共用这一入口，默认端点无需作为第二个路径传入。
		return windowsHookCommand(binary, omitDefaultHookSocket(goos, socket), args)
	}
	if harness == Claude {
		args += managedHookFlag
	}
	command := shellQuote(binary) + args
	if socket != "" {
		command += " --socket " + shellQuote(socket)
	}
	if harness == Codex {
		command += codexMarker
	}
	return command, nil
}

func windowsHookCommand(binary, socket, args string) (string, error) {
	// PowerShell 会把行首的双引号路径当成字符串。仅在路径需要引号时交给 cmd 执行。
	if !windowsSafePath.MatchString(binary) || socket != "" && !windowsSafePath.MatchString(socket) {
		program, err := quoteWindowsHookPath(binary)
		if err != nil {
			return "", err
		}
		binary = windowsCmdPrefix + program
		if socket != "" {
			socket, err = quoteWindowsHookPath(socket)
			if err != nil {
				return "", err
			}
		}
	}
	if socket != "" {
		args += " --socket " + socket
	}
	// 用不带引号的标记收尾，避免 cmd /c 剥离首尾引号。
	return binary + args + managedHookFlag, nil
}

func quoteWindowsHookPath(path string) (string, error) {
	// Windows 文件名不能包含双引号或控制字符。cmd 还可能展开百分号和感叹号。
	if path == "" || strings.ContainsAny(path, `"%!`) || strings.IndexFunc(path, func(r rune) bool { return r < 32 }) >= 0 {
		return "", fmt.Errorf("路径 %q 无法作为 Windows cmd Hook 的字面参数", path)
	}
	trailing := len(path) - len(strings.TrimRight(path, `\`))
	return `"` + path + strings.Repeat(`\`, trailing) + `"`, nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

// 托管标记必须且只能出现一次，兼容端点参数前后的两种顺序。
func managedHookSuffix(pathPattern string) string {
	socket := ` --socket ` + pathPattern
	return `(?:` + managedHookFlag + `(?:` + socket + `)?|` + socket + managedHookFlag + `)$`
}

func isManagedHookCommand(command, harness, event string) bool {
	command = strings.TrimSpace(command)
	if match := windowsManagedHook.FindStringSubmatch(command); match != nil {
		return match[1] == harness && match[2] == event
	}
	switch harness {
	case Codex:
		// 单凭注释无法区分托管 Hook 和用户自行串联的命令。
		if match := posixCodexHook.FindStringSubmatch(command); match != nil {
			return match[1] == event
		}
		match := legacyCodexHook.FindStringSubmatch(strings.TrimSuffix(command, codexMarker))
		return match != nil && (match[1] == "" || match[1] == event)
	case Antigravity:
		match := legacyAntigravity.FindStringSubmatch(command)
		return match != nil && match[1] == event
	case Claude:
		match := posixClaudeHook.FindStringSubmatch(command)
		return match != nil && match[1] == event
	}
	return false
}

func mergeCodex(root map[string]json.RawMessage, goos, binary, socket string) error {
	return mergeHookGroups(root, goos, binary, socket, Codex, codexHookEvents)
}

func mergeClaude(root map[string]json.RawMessage, goos, binary, socket string) error {
	return mergeHookGroups(root, goos, binary, socket, Claude, claudeHookEvents)
}

func mergeHookGroups(root map[string]json.RawMessage, goos, binary, socket, harness string, names []string) error {
	events := make(map[string]json.RawMessage)
	if existing, found := root["hooks"]; found {
		if err := json.Unmarshal(existing, &events); err != nil || events == nil {
			return fmt.Errorf("hooks 必须是 JSON 对象")
		}
	}
	for _, name := range names {
		groups, _, err := splitHookEvent(events[name], harness, name)
		if err != nil {
			return fmt.Errorf("%s Hook 配置无效：%w", name, err)
		}
		hook, err := makeHook(goos, binary, socket, harness, name)
		if err != nil {
			return err
		}
		matcher := ""
		if harness == Claude && name == notification {
			// 仅订阅交互表单，避免空闲提醒误触黄灯。
			matcher = elicitationDialog
		}
		encoded, err := appendMatchedHook(groups, matcher, hook)
		if err != nil {
			return err
		}
		events[name] = encoded
	}
	encoded, err := json.Marshal(events)
	if err == nil {
		root["hooks"] = encoded
	}
	return err
}

func appendMatchedHook(groups []json.RawMessage, matcher string, hook commandHook) ([]byte, error) {
	own, err := json.Marshal(matchedHooks{Matcher: matcher, Hooks: []commandHook{hook}})
	if err != nil {
		return nil, err
	}
	return json.Marshal(append(groups, own))
}

// 同时识别直接命令和带 matcher 的分组。保留未托管的原始 JSON 和分组扩展字段。
func splitHookEvent(data json.RawMessage, harness, event string) ([]json.RawMessage, []string, error) {
	var groups []json.RawMessage
	var managed []string
	if data != nil {
		if err := json.Unmarshal(data, &groups); err != nil {
			return nil, nil, fmt.Errorf("事件必须是数组")
		}
	}
	managedCommand := func(item json.RawMessage) bool {
		var hook struct{ Type, Command string }
		if json.Unmarshal(item, &hook) == nil && (hook.Type == "command" || hook.Type == "") &&
			isManagedHookCommand(hook.Command, harness, event) {
			managed = append(managed, hook.Command)
			return true
		}
		return false
	}
	kept := groups[:0]
	for _, rawGroup := range groups {
		var group map[string]json.RawMessage
		if json.Unmarshal(rawGroup, &group) != nil || group["hooks"] == nil {
			if !managedCommand(rawGroup) {
				kept = append(kept, rawGroup)
			}
			continue
		}
		var hooks []json.RawMessage
		if err := json.Unmarshal(group["hooks"], &hooks); err != nil {
			return nil, nil, fmt.Errorf("分组的 hooks 必须是数组")
		}
		other := hooks[:0]
		for _, item := range hooks {
			if !managedCommand(item) {
				other = append(other, item)
			}
		}
		if len(other) == len(hooks) {
			kept = append(kept, rawGroup)
			continue
		}
		fields := len(group)
		if group["matcher"] != nil {
			fields--
		}
		if len(other) == 0 && fields == 1 {
			continue
		}
		var err error
		group["hooks"], err = json.Marshal(other)
		if err != nil {
			return nil, nil, err
		}
		encoded, err := json.Marshal(group)
		if err != nil {
			return nil, nil, err
		}
		kept = append(kept, encoded)
	}
	return kept, managed, nil
}

func mergeAntigravity(root map[string]json.RawMessage, goos, binary, socket string) error {
	group := make(map[string]json.RawMessage)
	if existing, found := root["vibe-coding-light"]; found {
		if err := json.Unmarshal(existing, &group); err != nil || group == nil {
			return fmt.Errorf("Antigravity vibe-coding-light 分组必须是 JSON 对象")
		}
	}
	group["enabled"] = json.RawMessage("true")
	for _, entry := range []struct{ event, matcher string }{
		{sessionStart, ""}, {preInvocation, ""}, {postInvocation, ""}, {stop, ""},
		{preToolUse, askQuestion}, {postToolUse, ".*"},
	} {
		hook, err := makeHook(goos, binary, socket, Antigravity, entry.event)
		if err != nil {
			return err
		}
		groups, _, err := splitHookEvent(group[entry.event], Antigravity, entry.event)
		if err != nil {
			return fmt.Errorf("Antigravity %s Hook 配置无效：%w", entry.event, err)
		}
		var encoded []byte
		if entry.matcher != "" {
			encoded, err = appendMatchedHook(groups, entry.matcher, hook)
		} else {
			var own []byte
			own, err = json.Marshal(hook)
			if err != nil {
				return err
			}
			encoded, err = json.Marshal(append(groups, own))
		}
		if err != nil {
			return err
		}
		group[entry.event] = encoded
	}
	encoded, err := json.Marshal(group)
	if err == nil {
		root["vibe-coding-light"] = encoded
	}
	return err
}

func updateHooks(path string, update func(map[string]json.RawMessage) error) error {
	_, err := editHooks(path, func(root map[string]json.RawMessage) (bool, error) {
		return true, update(root)
	})
	return err
}

func editHooks(path string, update func(map[string]json.RawMessage) (bool, error)) (bool, error) {
	return editHarnessFile(path, func(before []byte) ([]byte, error) {
		root := make(map[string]json.RawMessage)
		if before != nil && (json.Unmarshal(before, &root) != nil || root == nil) {
			return nil, fmt.Errorf("Hook 配置文件 %s 必须是合法的 JSON 对象", path)
		}
		changed, err := update(root)
		if err != nil || !changed {
			return before, err
		}
		after, err := json.MarshalIndent(root, "", "  ")
		return append(after, '\n'), err
	})
}

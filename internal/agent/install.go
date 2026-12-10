package agent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

const (
	codexMarker     = " # 由 vibe-agent 管理"
	managedHookFlag = " --vibe-agent-managed"
	posixQuotedPath = `'(?:[^']|'\\'')*'`
)

var (
	codexHookEvents = []string{sessionStart, preToolUse, postToolUse, permissionRequest, userPromptSubmit, stop, sessionEnd}
	zcodeHookEvents = []string{sessionStart, userPromptSubmit, preToolUse, permissionRequest, postToolUse, postToolUseFailure, stop}

	windowsManagedHook = regexp.MustCompile(`^"[^"\x00-\x1f]+" hook --harness (codex|antigravity|zcode) --event ([A-Za-z]+)` + managedHookFlag + `(?: --socket "[^"\x00-\x1f]+")?$`)
	posixZCodeHook     = regexp.MustCompile(`^` + posixQuotedPath + ` hook --harness zcode --event ([A-Za-z]+)` + managedHookFlag + `(?: --socket ` + posixQuotedPath + `)?$`)
	legacyAntigravity  = regexp.MustCompile(`^` + posixQuotedPath + ` hook --harness antigravity --event ([A-Za-z]+)(?: --socket ` + posixQuotedPath + `)?$`)
	legacyCodexHook    = regexp.MustCompile(`^(?:vibe-agent|[^\s'";&|<>()$\x60]+/vibe-agent|'(?:[^']*/)?vibe-agent'|"(?:[^"$\x60]*/)?vibe-agent")` +
		`[ \t]+hook[ \t]+--harness[ \t]+codex(?:[ \t]+--event[ \t]+([A-Za-z]+))?(?:[ \t]+--socket[ \t]+` + posixQuotedPath + `)?$`)
)

type InstallOptions struct {
	Codex       bool
	Antigravity bool
	ZCode       bool
	CodexDir    string
	GeminiDir   string
	ZCodeConfig string
	Binary      string
	SocketPath  string
	ConfigPath  string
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

func Install(options InstallOptions, output io.Writer) error {
	if !options.Codex && !options.Antigravity && !options.ZCode {
		return fmt.Errorf("请指定 codex、antigravity、zcode 或 --all")
	}
	binary, err := binaryPath(options.Binary)
	if err != nil {
		return err
	}
	socket, err := ResolveSocket(options.ConfigPath, options.SocketPath)
	if err != nil {
		return err
	}
	if options.Codex && options.CodexDir == "" || options.Antigravity && options.GeminiDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("无法确定 Hook 安装目录：%w", err)
		}
		if options.CodexDir == "" {
			options.CodexDir = filepath.Join(home, ".codex")
		}
		if options.GeminiDir == "" {
			options.GeminiDir = filepath.Join(home, ".gemini", "config")
		}
	}
	if options.Codex {
		path := filepath.Join(options.CodexDir, "hooks.json")
		if err := updateHooks(path, func(root map[string]json.RawMessage) error {
			return mergeCodex(root, runtime.GOOS, binary, socket)
		}); err != nil {
			return fmt.Errorf("安装 Codex Hook 失败：%w", err)
		}
		if _, err := fmt.Fprintf(output, "已配置 Codex Hook 文件 %s\n", path); err != nil {
			return err
		}
		config := filepath.Join(options.CodexDir, "config.toml")
		if !codexHooksEnabled(config) {
			if _, err := fmt.Fprintf(output, "请在 %s 的 [features] 中设置 hooks = true。\n", config); err != nil {
				return err
			}
		}
	}
	if options.Antigravity {
		path := filepath.Join(options.GeminiDir, "hooks.json")
		if err := updateHooks(path, func(root map[string]json.RawMessage) error {
			return mergeAntigravity(root, runtime.GOOS, binary, socket)
		}); err != nil {
			return fmt.Errorf("安装 Antigravity Hook 失败：%w", err)
		}
		if _, err := fmt.Fprintf(output, "已配置 Antigravity Hook 文件 %s\n", path); err != nil {
			return err
		}
	}
	if options.ZCode {
		if options.SocketPath == "" {
			socket = omitDefaultHookSocket(socket)
		}
		if options.ZCodeConfig == "" {
			return writeZCodeHooks(output, runtime.GOOS, binary, socket)
		}
		if err := updateHooks(options.ZCodeConfig, func(root map[string]json.RawMessage) error {
			return mergeZCode(root, runtime.GOOS, binary, socket)
		}); err != nil {
			return fmt.Errorf("安装 ZCode Hook 失败：%w", err)
		}
		_, err := fmt.Fprintf(output, "已配置 ZCode Hook 文件 %s\n", options.ZCodeConfig)
		return err
	}
	return nil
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
	return commandHook{Type: "command", Command: command, Timeout: 2}, err
}

func buildHookCommandForOS(goos, binary, socket, harness, event string) (string, error) {
	args := " hook --harness " + harness + " --event " + event
	if goos == "windows" || harness == ZCode {
		args += managedHookFlag
	}
	if goos == "windows" {
		program, err := quoteWindowsHookPath(binary)
		if err != nil {
			return "", err
		}
		if socket != "" {
			endpoint, err := quoteWindowsHookPath(socket)
			if err != nil {
				return "", err
			}
			args += " --socket " + endpoint
		}
		return program + args, nil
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

func isManagedHookCommand(command, harness, event string) bool {
	command = strings.TrimSpace(command)
	if match := windowsManagedHook.FindStringSubmatch(command); match != nil {
		return match[1] == harness && match[2] == event
	}
	switch harness {
	case Codex:
		if strings.HasSuffix(command, codexMarker) {
			return true
		}
		match := legacyCodexHook.FindStringSubmatch(command)
		return match != nil && (match[1] == "" || match[1] == event)
	case Antigravity:
		match := legacyAntigravity.FindStringSubmatch(command)
		return match != nil && match[1] == event
	case ZCode:
		match := posixZCodeHook.FindStringSubmatch(command)
		return match != nil && match[1] == event
	}
	return false
}

func mergeCodex(root map[string]json.RawMessage, goos, binary, socket string) error {
	return mergeHookGroups(root, goos, binary, socket, Codex, codexHookEvents)
}

func mergeZCode(root map[string]json.RawMessage, goos, binary, socket string) error {
	return mergeHookGroups(root, goos, binary, socket, ZCode, zcodeHookEvents)
}

func mergeHookGroups(root map[string]json.RawMessage, goos, binary, socket, harness string, names []string) error {
	events := make(map[string]json.RawMessage)
	if existing, found := root["hooks"]; found {
		if err := json.Unmarshal(existing, &events); err != nil || events == nil {
			return fmt.Errorf("hooks 必须是 JSON 对象")
		}
	}
	for _, name := range names {
		groups, err := keepOtherMatchedHooks(events[name], harness, name)
		if err != nil {
			return fmt.Errorf("%s Hook 配置无效：%w", name, err)
		}
		hook, err := makeHook(goos, binary, socket, harness, name)
		if err != nil {
			return err
		}
		encoded, err := appendMatchedHook(groups, "", hook)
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

func keepOtherMatchedHooks(data json.RawMessage, harness, event string) ([]json.RawMessage, error) {
	var groups []json.RawMessage
	if data != nil {
		if err := json.Unmarshal(data, &groups); err != nil {
			return nil, err
		}
	}
	kept := groups[:0]
	for _, rawGroup := range groups {
		var group map[string]json.RawMessage
		if err := json.Unmarshal(rawGroup, &group); err != nil {
			return nil, err
		}
		if group["hooks"] == nil {
			kept = append(kept, rawGroup)
			continue
		}
		var hooks []json.RawMessage
		if err := json.Unmarshal(group["hooks"], &hooks); err != nil {
			return nil, err
		}
		other := keepOtherHooks(hooks, harness, event)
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
			return nil, err
		}
		encoded, err := json.Marshal(group)
		if err != nil {
			return nil, err
		}
		kept = append(kept, encoded)
	}
	return kept, nil
}

func keepOtherHooks(hooks []json.RawMessage, harness, event string) []json.RawMessage {
	other := hooks[:0]
	for _, item := range hooks {
		var hook commandHook
		if err := json.Unmarshal(item, &hook); err == nil && (hook.Type == "command" || hook.Type == "") &&
			isManagedHookCommand(hook.Command, harness, event) {
			continue
		}
		other = append(other, item)
	}
	return other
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
		var encoded []byte
		if entry.matcher != "" {
			groups, err := keepOtherMatchedHooks(group[entry.event], Antigravity, entry.event)
			if err != nil {
				return fmt.Errorf("Antigravity %s Hook 配置无效：%w", entry.event, err)
			}
			encoded, err = appendMatchedHook(groups, entry.matcher, hook)
			if err != nil {
				return err
			}
		} else {
			var hooks []json.RawMessage
			if existing, found := group[entry.event]; found {
				if err := json.Unmarshal(existing, &hooks); err != nil {
					return fmt.Errorf("Antigravity %s Hook 配置无效：%w", entry.event, err)
				}
			}
			own, err := json.Marshal(hook)
			if err != nil {
				return err
			}
			encoded, err = json.Marshal(append(keepOtherHooks(hooks, Antigravity, entry.event), own))
			if err != nil {
				return err
			}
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
	root := make(map[string]json.RawMessage)
	mode := os.FileMode(0600)
	var before []byte
	info, err := os.Lstat(path)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			path, err = filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
			info, err = os.Stat(path)
			if err != nil {
				return err
			}
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("Hook 配置路径 %s 不是常规文件", path)
		}
		mode = info.Mode().Perm()
		before, err = os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(before, &root); err != nil || root == nil {
			return fmt.Errorf("Hook 配置文件 %s 必须是合法的 JSON 对象", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := update(root); err != nil {
		return err
	}
	after, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	after = append(after, '\n')
	if bytes.Equal(before, after) {
		return nil
	}
	return replaceFile(path, after, mode)
}

func replaceFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".vibe-hooks-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func codexHooksEnabled(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	features := false
	for scanner.Scan() {
		line, _, _ := strings.Cut(scanner.Text(), "#")
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "["), "]"))
			features = strings.HasSuffix(line, "]") && strings.Trim(section, `"'`) == "features"
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if features && ok && strings.Trim(strings.TrimSpace(key), `"'`) == "hooks" {
			return strings.TrimSpace(value) == "true"
		}
	}
	return false
}

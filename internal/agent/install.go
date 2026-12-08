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
	"strings"
)

const codexMarker = " # 由 vibe-agent 管理"

var legacyCodexHook = regexp.MustCompile(`^\s*(?:vibe-agent|[^\s'"]*/vibe-agent|'(?:[^']*/)?vibe-agent'|"(?:[^"]*/)?vibe-agent")\s+hook\s`)

type InstallOptions struct {
	Codex       bool
	Antigravity bool
	CodexDir    string
	GeminiDir   string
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
	if !options.Codex && !options.Antigravity {
		return fmt.Errorf("请指定 codex、antigravity 或 --all")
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
			return mergeCodex(root, binary, socket)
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
			return mergeAntigravity(root, binary, socket)
		}); err != nil {
			return fmt.Errorf("安装 Antigravity Hook 失败：%w", err)
		}
		if _, err := fmt.Fprintf(output, "已配置 Antigravity Hook 文件 %s\n", path); err != nil {
			return err
		}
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

func makeHook(binary, socket, harness, event string) commandHook {
	command := shellQuote(binary) + " hook --harness " + harness + " --event " + event + " --socket " + shellQuote(socket)
	if harness == Codex {
		command += codexMarker
	}
	return commandHook{Type: "command", Command: command, Timeout: 2}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func mergeCodex(root map[string]json.RawMessage, binary, socket string) error {
	events := make(map[string]json.RawMessage)
	if existing, found := root["hooks"]; found {
		if err := json.Unmarshal(existing, &events); err != nil || events == nil {
			return fmt.Errorf("Codex hooks 必须是 JSON 对象")
		}
	}
	for _, name := range []string{sessionStart, preToolUse, postToolUse, permissionRequest, userPromptSubmit, stop, sessionEnd} {
		groups, err := keepOtherCodexHooks(events[name])
		if err != nil {
			return fmt.Errorf("Codex %s Hook 配置无效：%w", name, err)
		}
		own, err := json.Marshal(matchedHooks{Hooks: []commandHook{makeHook(binary, socket, Codex, name)}})
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(append(groups, own))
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

func keepOtherCodexHooks(data json.RawMessage) ([]json.RawMessage, error) {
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
		other := hooks[:0]
		for _, item := range hooks {
			var hook commandHook
			if err := json.Unmarshal(item, &hook); err == nil &&
				(strings.HasSuffix(hook.Command, codexMarker) || legacyCodexHook.MatchString(hook.Command)) {
				continue
			}
			other = append(other, item)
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

func mergeAntigravity(root map[string]json.RawMessage, binary, socket string) error {
	hook := func(event string) []commandHook {
		return []commandHook{makeHook(binary, socket, Antigravity, event)}
	}
	group := map[string]any{
		"enabled":      true,
		sessionStart:   hook(sessionStart),
		preInvocation:  hook(preInvocation),
		postInvocation: hook(postInvocation),
		stop:           hook(stop),
		preToolUse:     []matchedHooks{{Matcher: askQuestion, Hooks: hook(preToolUse)}},
		postToolUse:    []matchedHooks{{Matcher: ".*", Hooks: hook(postToolUse)}},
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

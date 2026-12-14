package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
)

type hookTarget struct {
	harness string
	name    string
	path    string
	merge   func(map[string]json.RawMessage, string, string, string) error
}

type hookResult struct {
	Harness             string        `json:"harness"`
	Path                string        `json:"path"`
	Changed             bool          `json:"changed"`
	FeatureHooksEnabled *bool         `json:"featureHooksEnabled,omitempty"`
	Commands            []HookCommand `json:"commands,omitempty"`
	Message             string        `json:"message,omitempty"`
}

func (o *InstallOptions) resolveDirs() error {
	if o.Codex && o.CodexDir == "" || o.Antigravity && o.GeminiDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("无法确定 Hook 安装目录：%w", err)
		}
		if o.CodexDir == "" {
			o.CodexDir = filepath.Join(home, ".codex")
		}
		if o.GeminiDir == "" {
			o.GeminiDir = filepath.Join(home, ".gemini", "config")
		}
	}
	return nil
}

func (o InstallOptions) targets() []hookTarget {
	var targets []hookTarget
	if o.Codex {
		targets = append(targets, hookTarget{Codex, "Codex", filepath.Join(o.CodexDir, "hooks.json"), mergeCodex})
	}
	if o.Antigravity {
		targets = append(targets, hookTarget{Antigravity, "Antigravity", filepath.Join(o.GeminiDir, "hooks.json"), mergeAntigravity})
	}
	if o.ZCode {
		targets = append(targets, hookTarget{ZCode, "ZCode", o.ZCodeConfig, mergeZCode})
	}
	return targets
}

func Install(options InstallOptions, output io.Writer) error {
	return options.manageHooks(output, false)
}

func Uninstall(options InstallOptions, output io.Writer) error {
	return options.manageHooks(output, true)
}

func (o InstallOptions) manageHooks(output io.Writer, remove bool) error {
	if !o.Codex && !o.Antigravity && !o.ZCode {
		return fmt.Errorf("请指定 codex、antigravity、zcode 或 --all")
	}
	if err := o.resolveDirs(); err != nil {
		return err
	}
	var binary, socket string
	if !remove {
		var err error
		binary, err = binaryPath(o.Binary)
		if err != nil {
			return err
		}
		socket, err = ResolveSocket(o.ConfigPath, o.SocketPath)
		if err != nil {
			return err
		}
	}
	var results []hookResult
	for _, target := range o.targets() {
		endpoint := socket
		if target.harness == ZCode && o.SocketPath == "" {
			endpoint = omitDefaultHookSocket(runtime.GOOS, socket)
		}
		result, err := target.apply(runtime.GOOS, binary, endpoint, remove, o.EnableCodexFeature)
		if err != nil {
			return fmt.Errorf("更新 %s Hook 失败：%w", target.name, err)
		}
		if o.JSON {
			results = append(results, result)
		} else if result.Commands != nil {
			if err := printZCodeCommands(output, result.Commands); err != nil {
				return err
			}
		} else if _, err := fmt.Fprintln(output, result.Message); err != nil {
			return err
		}
	}
	if o.JSON {
		return json.NewEncoder(output).Encode(map[string]any{"ok": true, "results": results})
	}
	return nil
}

func (target hookTarget) apply(goos, binary, socket string, remove, enableFeature bool) (hookResult, error) {
	result := hookResult{Harness: target.harness, Path: target.path}
	if target.harness == ZCode && target.path == "" {
		if remove {
			result.Message = "未指定 --zcode-config，未修改文件。请在 ZCode Desktop 的 Settings → Hooks 中移除托管命令。"
			return result, nil
		}
		commands, err := zcodeCommands(goos, binary, socket)
		result.Commands = commands
		return result, err
	}
	changed, err := editHooks(target.path, func(root map[string]json.RawMessage) (bool, error) {
		if remove {
			managed, err := scanManagedHooks(root, target.harness, true)
			return len(managed) > 0, err
		}
		return true, target.merge(root, goos, binary, socket)
	})
	if err != nil {
		return result, err
	}
	result.Changed = changed
	if remove {
		result.Message = fmt.Sprintf("%s 未发现托管 Hook，文件未变更 %s", target.name, target.path)
		if changed {
			result.Message = fmt.Sprintf("已移除 %s 托管 Hook %s", target.name, target.path)
		}
		return result, nil
	}
	result.Message = fmt.Sprintf("已配置 %s Hook 文件 %s", target.name, target.path)
	if target.harness == Codex {
		config := filepath.Join(filepath.Dir(target.path), "config.toml")
		enabled := codexHooksEnabled(config)
		if enableFeature && !enabled {
			if err := enableCodexHooksFeature(config); err != nil {
				return result, fmt.Errorf("启用 Codex hooks 功能失败：%w", err)
			}
			enabled, result.Changed = true, true
		}
		result.FeatureHooksEnabled = &enabled
		if !enabled {
			result.Message += fmt.Sprintf("\n请在 %s 的 [features] 中设置 hooks = true。", config)
		}
	}
	return result, nil
}

// 检查和卸载共用同一套托管命令识别规则。未找到托管命令时不改写任何字节。
func scanManagedHooks(root map[string]json.RawMessage, harness string, remove bool) ([]string, error) {
	key := "hooks"
	if harness == Antigravity {
		key = "vibe-coding-light"
	}
	if root[key] == nil {
		return nil, nil
	}
	var events map[string]json.RawMessage
	if json.Unmarshal(root[key], &events) != nil || events == nil {
		return nil, fmt.Errorf("%s 必须是 JSON 对象", key)
	}
	var commands []string
	for event, raw := range events {
		if len(raw) == 0 || raw[0] != '[' {
			continue
		}
		kept, found, err := splitHookEvent(raw, harness, event)
		if err != nil {
			return nil, err
		}
		commands = append(commands, found...)
		if !remove || len(found) == 0 {
			continue
		}
		if len(kept) == 0 {
			delete(events, event)
		} else {
			events[event], err = json.Marshal(kept)
			if err != nil {
				return nil, err
			}
		}
	}
	if remove && len(commands) != 0 {
		data, err := json.Marshal(events)
		if err != nil {
			return nil, err
		}
		root[key] = data
	}
	return commands, nil
}

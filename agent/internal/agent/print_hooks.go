package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"path"
	"runtime"
	"strings"
)

type PrintHooksOptions struct {
	Harness    string
	OS         string
	Binary     string
	SocketPath string
	ConfigPath string
}

func WriteHooks(output io.Writer, options PrintHooksOptions) error {
	if options.OS == "" {
		options.OS = runtime.GOOS
	}
	switch options.OS {
	case "windows", "darwin", "linux":
	default:
		return fmt.Errorf("未知目标系统 %q，请指定 windows、darwin 或 linux", options.OS)
	}
	if options.Harness != ZCode && options.Harness != Codex && options.Harness != Antigravity {
		return fmt.Errorf("未知 Hook 来源 %q，请指定 zcode、codex 或 antigravity", options.Harness)
	}
	binary, socket, err := options.paths()
	if err != nil {
		return err
	}
	if options.Harness == ZCode {
		return writeZCodeHooks(output, options.OS, binary, socket)
	}
	root := make(map[string]json.RawMessage)
	merge := mergeCodex
	if options.Harness == Antigravity {
		merge = mergeAntigravity
	}
	if err := merge(root, options.OS, binary, socket); err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(root)
}

func (options PrintHooksOptions) paths() (string, string, error) {
	if options.OS == runtime.GOOS {
		binary, err := binaryPath(options.Binary)
		if err != nil {
			return "", "", err
		}
		socket, err := ResolveSocket(options.ConfigPath, options.SocketPath)
		if options.SocketPath == "" {
			socket = omitDefaultHookSocket(socket)
		}
		return binary, socket, err
	}

	// 跨平台时按原样保留目标路径，只在显式指定时读取代理配置。
	binary, socket := options.Binary, options.SocketPath
	if binary == "" {
		binary = "vibe-agent"
		if options.OS == "windows" {
			binary += ".exe"
		}
	}
	if socket == "" && options.ConfigPath != "" {
		config, err := loadConfig(options.ConfigPath, true, Config{}, func(string) (string, bool) { return "", false })
		if err != nil {
			return "", "", err
		}
		socket = config.SocketPath
		if options.OS != "windows" && path.Clean(socket) == DefaultSocket {
			socket = ""
		}
	}
	return binary, socket, nil
}

func omitDefaultHookSocket(socket string) string {
	defaultPath, err := absoluteSocket(defaultSocketPath())
	if err == nil && (socket == defaultPath || runtime.GOOS == "windows" && strings.EqualFold(socket, defaultPath)) {
		return ""
	}
	return socket
}

type HookCommand struct {
	Event   string `json:"event"`
	Command string `json:"command"`
}

func zcodeCommands(goos, binary, socket string) ([]HookCommand, error) {
	commands := make([]HookCommand, 0, len(zcodeHookEvents))
	for _, event := range zcodeHookEvents {
		command, err := buildHookCommandForOS(goos, binary, socket, ZCode, event)
		if err != nil {
			return nil, err
		}
		commands = append(commands, HookCommand{Event: event, Command: command})
	}
	return commands, nil
}

func writeZCodeHooks(output io.Writer, goos, binary, socket string) error {
	commands, err := zcodeCommands(goos, binary, socket)
	if err != nil {
		return err
	}
	return printZCodeCommands(output, commands)
}

func printZCodeCommands(output io.Writer, commands []HookCommand) error {
	var text strings.Builder
	fmt.Fprintln(&text, "在 ZCode Desktop 的 Settings → Hooks 中按事件添加下列命令。")
	for _, entry := range commands {
		fmt.Fprintf(&text, "\n%s\n%s\n", entry.Event, entry.Command)
	}
	_, err := io.WriteString(output, text.String())
	return err
}

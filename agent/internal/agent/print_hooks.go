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
	var merge func(map[string]json.RawMessage, string, string, string) error
	switch options.Harness {
	case Codex:
		merge = mergeCodex
	case Antigravity:
		merge = mergeAntigravity
	case Claude:
		merge = mergeClaude
	default:
		return fmt.Errorf("未知 Hook 来源 %q，请指定 codex、antigravity 或 claude", options.Harness)
	}
	binary, socket, err := options.paths()
	if err != nil {
		return err
	}
	if options.SocketPath == "" {
		socket = omitDefaultHookSocket(options.OS, socket)
	}
	root := make(map[string]json.RawMessage)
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
	}
	return binary, socket, nil
}

func omitDefaultHookSocket(goos, socket string) string {
	if socket == "" {
		return ""
	}
	if goos == "windows" {
		defaultPath, err := absoluteSocket(defaultSocketPath())
		if err == nil && strings.EqualFold(socket, defaultPath) {
			return ""
		}
	} else if path.Clean(socket) == DefaultSocket {
		return ""
	}
	return socket
}

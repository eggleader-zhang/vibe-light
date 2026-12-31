package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

type InspectOptions struct {
	Binary         string
	CodexDir       string
	GeminiDir      string
	ClaudeDir      string
	DSHSessionsDir string
	ConfigPath     string
}

type Inspection struct {
	ConfigSummary
	ConfigExists      bool              `json:"configExists"`
	DefaultDeviceID   string            `json:"defaultDeviceId"`
	DefaultDeviceName string            `json:"defaultDeviceName"`
	CurrentBinary     string            `json:"currentBinary"`
	DaemonRunning     bool              `json:"daemonRunning"`
	StatusStdio       bool              `json:"statusStdio"`
	Harnesses         HarnessInspection `json:"harnesses"`
}

type HookInspection struct {
	HooksInstalled bool `json:"hooksInstalled"`
	PathMismatch   bool `json:"pathMismatch"`
}

type HarnessInspection struct {
	Codex struct {
		HookInspection
		Detected            bool   `json:"detected"`
		HooksPath           string `json:"hooksPath"`
		ConfigPath          string `json:"configPath"`
		FeatureHooksEnabled bool   `json:"featureHooksEnabled"`
	} `json:"codex"`
	Antigravity struct {
		HookInspection
		Detected       bool   `json:"detected"`
		HooksPath      string `json:"hooksPath"`
		CLIInstalled   bool   `json:"cliInstalled"`
		CLIPath        string `json:"cliPath"`
		CLIVersion     string `json:"cliVersion"`
		UsageEnabled   bool   `json:"usageEnabled"`
		UsageSupported bool   `json:"usageSupported"`
	} `json:"antigravity"`
	DSH struct {
		Detected    bool   `json:"detected"`
		Enabled     bool   `json:"enabled"`
		SessionsDir string `json:"sessionsDir"`
	} `json:"dsh"`
	Claude struct {
		HookInspection
		Detected  bool   `json:"detected"`
		HooksPath string `json:"hooksPath"`
	} `json:"claude"`
}

func Inspect(ctx context.Context, options InspectOptions) (Inspection, error) {
	return inspect(ctx, options, QueryStatus)
}

func inspect(ctx context.Context, options InspectOptions, query func(context.Context, string) (StatusSnapshot, error)) (Inspection, error) {
	path, _, err := ConfigPath(options.ConfigPath)
	if err != nil {
		return Inspection{}, err
	}
	defaults := DefaultConfig()
	cfg, err := loadConfig(path, false, defaults, os.LookupEnv)
	if err != nil {
		return Inspection{}, err
	}
	if err := cfg.normalizeRelay(); err != nil {
		return Inspection{}, err
	}
	cfg.SocketPath, err = absoluteSocket(cfg.SocketPath)
	if err != nil {
		return Inspection{}, err
	}
	if options.DSHSessionsDir != "" {
		cfg.DSHSessionsDir = options.DSHSessionsDir
	}
	binary, err := binaryPath(options.Binary)
	if err != nil {
		return Inspection{}, err
	}
	_, statErr := os.Stat(path)
	result := Inspection{
		StatusStdio:   true,
		ConfigSummary: cfg.summary(path), ConfigExists: statErr == nil, CurrentBinary: binary,
		DefaultDeviceID: defaults.DeviceID, DefaultDeviceName: defaults.DeviceName,
	}
	dirs := InstallOptions{
		Codex: true, Antigravity: true, Claude: true,
		CodexDir: options.CodexDir, GeminiDir: options.GeminiDir, ClaudeDir: options.ClaudeDir,
	}
	if err := dirs.resolveDirs(); err != nil {
		return Inspection{}, err
	}
	h := &result.Harnesses
	for _, target := range dirs.targets() {
		state, err := target.inspect(runtime.GOOS, binary)
		if err != nil {
			return Inspection{}, fmt.Errorf("检查 %s Hook 失败：%w", target.name, err)
		}
		switch target.harness {
		case Codex:
			h.Codex.HookInspection = state
			h.Codex.Detected = isDirectory(dirs.CodexDir)
			h.Codex.HooksPath = target.path
			h.Codex.ConfigPath = filepath.Join(dirs.CodexDir, "config.toml")
			h.Codex.FeatureHooksEnabled = codexHooksEnabled(h.Codex.ConfigPath)
		case Antigravity:
			h.Antigravity.HookInspection = state
			h.Antigravity.Detected = isDirectory(dirs.GeminiDir)
			h.Antigravity.HooksPath = target.path
		case Claude:
			h.Claude.HookInspection = state
			h.Claude.Detected = isDirectory(dirs.ClaudeDir)
			h.Claude.HooksPath = target.path
		}
	}
	sessions := cfg.dshSessionsDir()
	h.DSH.SessionsDir = cfg.publicText(sessions)
	h.DSH.Enabled = sessions != ""
	h.DSH.Detected = isDirectory(sessions)

	// 这里只探测本地版本，不读取登录状态或联网查询余量。
	cli, installed := resolveAgyBinary(cfg.AgyBinPath)
	h.Antigravity.CLIInstalled = installed
	h.Antigravity.CLIPath = cfg.publicText(cli)
	h.Antigravity.UsageEnabled = cfg.antigravityEnabled(installed)
	if installed {
		versionCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		version, _ := readAgyVersion(versionCtx, agyExec{proxyURL: cfg.AgyProxyURL}, cli)
		cancel()
		h.Antigravity.CLIVersion = cfg.publicText(version)
		h.Antigravity.UsageSupported = supportsAgyUsage(version)
	}

	// 端点文件可能已失效，只有本机代理实际响应状态查询才算运行中。
	probe, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	_, err = query(probe, cfg.SocketPath)
	result.DaemonRunning = err == nil
	return result, nil
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (target hookTarget) inspect(goos, binary string) (HookInspection, error) {
	data, err := os.ReadFile(target.path)
	if errors.Is(err, os.ErrNotExist) {
		return HookInspection{}, nil
	}
	if err != nil {
		return HookInspection{}, err
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(data, &root) != nil || root == nil {
		return HookInspection{}, fmt.Errorf("Hook 配置必须是合法的 JSON 对象")
	}
	commands, err := scanManagedHooks(root, target.harness, false)
	if err != nil {
		return HookInspection{}, err
	}
	result := HookInspection{HooksInstalled: len(commands) > 0}
	for _, command := range commands {
		// 旧版 Windows 命令即使路径没变，也需要桌面端重新安装以兼容 PowerShell。
		legacy := goos == "windows" && strings.HasPrefix(strings.TrimSpace(command), `"`)
		if legacy || !hookBinaryMatches(command, binary) {
			result.PathMismatch = true
			break
		}
	}
	return result, nil
}

var hookProgram = regexp.MustCompile(`^(` + posixQuotedPath + `|"[^"]+"|[^'" \t]+)[ \t]+hook[ \t]+`)

// 只解析安装器生成的可执行文件参数，不执行命令，也不把端点路径当作程序名。
func hookBinaryMatches(command, binary string) bool {
	command = strings.TrimPrefix(strings.TrimSpace(command), windowsCmdPrefix)
	match := hookProgram.FindStringSubmatch(command)
	if match == nil {
		return false
	}
	program := match[1]
	switch program[0] {
	case '\'':
		program = strings.ReplaceAll(program[1:len(program)-1], `'\''`, "'")
	case '"':
		program = program[1 : len(program)-1]
	}
	if program == binary {
		return true
	}
	path, err := filepath.Abs(program)
	if err != nil {
		return false
	}
	if path == binary || runtime.GOOS == "windows" && strings.EqualFold(path, binary) {
		return true
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	expected, err := filepath.EvalSymlinks(binary)
	return err == nil && actual == expected
}

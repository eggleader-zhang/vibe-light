package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	agyOutputLimit    = 256 << 10
	agyCommandTimeout = 15 * time.Second
	agyMinVersion     = "1.5.22"
)

func resolveAgyBinary(override string) (string, bool) {
	check := func(path string) (string, bool) {
		path, err := filepath.Abs(path)
		if err != nil {
			return "", false
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, true
		}
		return "", false
	}
	// 显式路径失效时不执行同名的其他程序。
	if override != "" {
		return check(override)
	}
	if path, err := exec.LookPath("agy"); err == nil {
		return check(path)
	}
	if runtime.GOOS == "windows" {
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			if path, ok := check(filepath.Join(dir, "agy", "bin", "agy.exe")); ok {
				return path, true
			}
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	if runtime.GOOS == "windows" {
		return check(filepath.Join(home, "AppData", "Local", "agy", "bin", "agy.exe"))
	}
	return check(filepath.Join(home, ".local", "bin", "agy"))
}

type agyCommand string

const (
	agyVersion     agyCommand = "--version"
	agyLoginStatus agyCommand = "login --status"
	agyUsage       agyCommand = "usage --json"
)

type agyRunner interface {
	run(ctx context.Context, path string, command agyCommand) ([]byte, error)
}

type agyExec struct {
	proxyURL string
}

var (
	errAgyOutputLimit = errors.New("agy 输出超过 256 KiB")
	errAgyTimeout     = errors.New("agy 命令执行超时")
	errAgyExit        = errors.New("agy 命令返回非零退出码")
)

// 超限时立即取消子进程，既限制内存，也避免一直等待其关闭输出管道。
type agyOutput struct {
	data     []byte
	cancel   context.CancelFunc
	exceeded bool
}

func (out *agyOutput) Write(p []byte) (int, error) {
	n := min(len(p), agyOutputLimit-len(out.data))
	out.data = append(out.data, p[:n]...)
	if n < len(p) {
		out.exceeded = true
		out.cancel()
		return n, errAgyOutputLimit
	}
	return n, nil
}

func (a agyExec) run(parent context.Context, path string, command agyCommand) ([]byte, error) {
	switch command {
	case agyVersion, agyLoginStatus, agyUsage:
	default:
		return nil, fmt.Errorf("不支持的 agy 命令")
	}
	ctx, cancel := context.WithTimeout(parent, agyCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, strings.Fields(string(command))...)
	hideCommandWindow(cmd)
	cmd.WaitDelay = 200 * time.Millisecond
	cmd.Env = agyEnvironment(cmd.Environ(), a.proxyURL)
	out := &agyOutput{cancel: cancel}
	cmd.Stdout = out
	if command != agyUsage {
		// 部分版本将状态提示写到标准错误，额度则严格只读取标准输出。
		cmd.Stderr = out
	}
	err := cmd.Run()
	if out.exceeded {
		return nil, errAgyOutputLimit
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, errAgyTimeout
	}
	if err != nil {
		var exit *exec.ExitError
		if ctx.Err() == nil && errors.As(err, &exit) && exit.Exited() {
			return nil, errAgyExit
		}
		return nil, fmt.Errorf("无法运行 agy，请检查安装路径和执行权限")
	}
	return out.data, nil
}

func agyEnvironment(env []string, proxy string) []string {
	// 预分配容量：最多追加 6 个代理变量和 1 个自动更新开关。
	child := make([]string, 0, len(env)+7)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "VIBE_TOKEN", "VIBE_AGY_PROXY_URL", "AGY_CLI_DISABLE_AUTO_UPDATE":
			// 剔除敏感变量，并按大小写无关方式去除旧的自动更新开关，避免重复或旧值干扰。
			continue
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
			if proxy != "" {
				continue
			}
		}
		child = append(child, entry)
	}
	if proxy != "" {
		for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
			child = append(child, key+"="+proxy)
		}
	}
	// 始终禁用 agy 后台自动更新，避免其派生无隐藏窗口的孙子进程或抢占锁。
	child = append(child, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	return child
}

var (
	agyVersionPattern = regexp.MustCompile(`(?:^|[^0-9.])([0-9]+\.[0-9]+\.[0-9]+)(?:$|[^0-9.]|\.(?:\s|$))`)
	agyEmailPattern   = regexp.MustCompile(`(?i)\bsigned\s+in\s+as\s+<?([a-z0-9._%+'-]+@[a-z0-9-]+(?:\.[a-z0-9-]+)+)`)
)

func extractAgyVersion(output string) string {
	if match := agyVersionPattern.FindStringSubmatch(output); match != nil {
		return match[1]
	}
	return ""
}

func supportsAgyUsage(version string) bool {
	parts := strings.Split(extractAgyVersion(version), ".")
	if len(parts) != 3 {
		return false
	}
	var numbers [3]uint64
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return false
		}
		numbers[i] = n
	}
	major, minor, patch := numbers[0], numbers[1], numbers[2]
	return major > 1 || major == 1 && (minor > 5 || minor == 5 && patch >= 22)
}

// 只保留已知的安全错误，避免把命令输出、路径或网络错误中的凭据带入上报。
func agyCommandError(command agyCommand, err error) error {
	switch {
	case errors.Is(err, errAgyOutputLimit):
		return errAgyOutputLimit
	case errors.Is(err, errAgyTimeout), errors.Is(err, context.DeadlineExceeded):
		return errAgyTimeout
	default:
		return fmt.Errorf("agy %s 执行失败，请检查安装、权限和网络", command)
	}
}

func readAgyVersion(ctx context.Context, runner agyRunner, path string) (string, error) {
	data, err := runner.run(ctx, path, agyVersion)
	if err != nil {
		return "", agyCommandError(agyVersion, err)
	}
	version := extractAgyVersion(string(data))
	if version == "" {
		return "", fmt.Errorf("无法识别 agy 版本")
	}
	return version, nil
}

func readAgyLogin(ctx context.Context, runner agyRunner, path string) (string, string, error) {
	data, err := runner.run(ctx, path, agyLoginStatus)
	if errors.Is(err, errAgyExit) {
		return "signed_out", "", nil
	}
	if err != nil {
		return "error", "", agyCommandError(agyLoginStatus, err)
	}
	if match := agyEmailPattern.FindSubmatch(data); match != nil {
		return "signed_in", strings.ToLower(string(match[1])), nil
	}
	text := strings.ToLower(string(data))
	if strings.Contains(text, "signed out") || strings.Contains(text, "not signed in") {
		return "signed_out", "", nil
	}
	return "error", "", fmt.Errorf("无法识别 agy 登录状态")
}

func readAgyUsage(ctx context.Context, runner agyRunner, path string) (json.RawMessage, error) {
	data, err := runner.run(ctx, path, agyUsage)
	if err != nil {
		return nil, agyCommandError(agyUsage, err)
	}
	if len(data) > agyOutputLimit {
		return nil, errAgyOutputLimit
	}
	data = bytes.TrimSpace(data)
	if len(data) < 2 || data[0] != '{' || !json.Valid(data) || len(bytes.TrimSpace(data[1:len(data)-1])) == 0 {
		return nil, fmt.Errorf("agy usage --json 未返回合法的非空 JSON 对象")
	}
	return json.RawMessage(data), nil
}

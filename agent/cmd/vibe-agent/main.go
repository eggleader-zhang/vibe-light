package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"home-hub-cloud/agent/internal/agent"
)

var version = "dev"

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, input io.Reader, output, stderr io.Writer) error {
	root := flags("vibe-agent", stderr)
	configPath := root.String("config", "", "代理配置文件路径")
	showVersion := root.Bool("version", false, "输出版本号")
	root.Usage = func() { usage(stderr) }
	if err := root.Parse(args); err != nil {
		return err
	}
	args = root.Args()
	if *showVersion {
		return printVersion(args, output)
	}
	if len(args) == 0 {
		usage(output)
		return nil
	}
	command := args[0]
	args = args[1:]
	switch command {
	case "daemon":
		return runDaemon(args, *configPath, input, output, stderr)
	case "hook":
		runHook(args, *configPath, input, output)
		return nil
	case "config-save", "test-connection":
		return runConfigCommand(command, args, *configPath, input, output, stderr)
	case "install", "uninstall":
		return runManageHooks(command, args, *configPath, output, stderr)
	case "inspect":
		return runInspect(args, *configPath, output, stderr)
	case "print-hooks":
		return runPrintHooks(args, *configPath, output, stderr)
	case "status":
		return runStatus(command, args, *configPath, output, stderr, agent.QueryStatus, agent.WriteStatusTable)
	case "antigravity-sync":
		return runStatus(command, args, *configPath, output, stderr, agent.RefreshAntigravity, agent.WriteAntigravityStatus)
	case "launchd-plist":
		return runPlist(args, *configPath, output, stderr)
	case "version":
		return printVersion(args, output)
	default:
		return fmt.Errorf("未知子命令 %q，请运行 vibe-agent --help", command)
	}
}

func runConfigCommand(command string, args []string, configPath string, input io.Reader, output, stderr io.Writer) error {
	set := flags(command, stderr)
	set.StringVar(&configPath, "config", configPath, "代理配置文件路径")
	stdin := set.Bool("stdin-json", false, "从标准输入读取 JSON 配置对象")
	if err := parseFlags(set, args); err != nil {
		return err
	}
	if command == "test-connection" {
		if !*stdin {
			input = nil
		} else if input == nil {
			input = strings.NewReader("")
		}
		return json.NewEncoder(output).Encode(agent.TestConnection(context.Background(), configPath, input))
	}
	if !*stdin {
		return writeJSONError(output, fmt.Errorf("config-save 需要 --stdin-json，请从标准输入传入配置"))
	}
	summary, err := agent.SaveConfigJSON(configPath, input)
	if err != nil {
		return writeJSONError(output, err)
	}
	return json.NewEncoder(output).Encode(struct {
		OK bool `json:"ok"`
		agent.ConfigSummary
	}{true, summary})
}

func writeJSONError(output io.Writer, err error) error {
	if encodeErr := json.NewEncoder(output).Encode(map[string]any{"ok": false, "error": err.Error()}); encodeErr != nil {
		return encodeErr
	}
	return err
}

func printVersion(args []string, output io.Writer) error {
	if len(args) != 0 {
		return fmt.Errorf("version 不接受额外参数")
	}
	_, err := fmt.Fprintln(output, version)
	return err
}

func runDaemon(args []string, configPath string, input io.Reader, output, stderr io.Writer) error {
	var pipe bool
	config, err := daemonOptions(args, configPath, stderr, &pipe)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logger := log.New(stderr, "", log.LstdFlags)
	if pipe {
		return agent.RunDesktopDaemon(ctx, config, logger, input, output)
	}
	return agent.RunDaemon(ctx, config, logger)
}

func loadDaemonConfig(args []string, configPath string, stderr io.Writer) (agent.Config, error) {
	return daemonOptions(args, configPath, stderr, new(bool))
}

func daemonOptions(args []string, configPath string, stderr io.Writer, pipe *bool) (agent.Config, error) {
	set := flags("daemon", stderr)
	set.BoolVar(pipe, "status-stdio", false, "通过桌面父进程的标准输入输出管道查询状态")
	set.StringVar(&configPath, "config", configPath, "代理配置文件路径")
	set.String("relay-url", "", "中转服务基址")
	set.String("token", "", "中转服务上报密钥")
	set.String("device-id", "", "设备标识")
	set.String("device-name", "", "设备显示名称")
	set.String("socket", "", "本机端点路径")
	set.String("dsh-sessions-dir", "", "DeepSeek Harness 会话目录，填 off 关闭监听")
	set.String("agy-bin", "", "Antigravity CLI 可执行文件路径")
	set.String("agy-proxy-url", "", "仅供 agy 子进程使用的代理地址")
	if err := parseFlags(set, args); err != nil {
		return agent.Config{}, err
	}
	config, err := agent.LoadConfig(configPath)
	if err != nil {
		return agent.Config{}, err
	}
	destinations := map[string]*string{
		"relay-url":        &config.RelayURL,
		"token":            &config.Token,
		"device-id":        &config.DeviceID,
		"device-name":      &config.DeviceName,
		"socket":           &config.SocketPath,
		"dsh-sessions-dir": &config.DSHSessionsDir,
		"agy-bin":          &config.AgyBinPath,
		"agy-proxy-url":    &config.AgyProxyURL,
	}
	set.Visit(func(entry *flag.Flag) {
		if destination := destinations[entry.Name]; destination != nil {
			*destination = entry.Value.String()
		}
	})
	return config, nil
}

func runHook(args []string, configPath string, input io.Reader, output io.Writer) {
	set := flags("hook", io.Discard)
	options := agent.HookOptions{ConfigPath: configPath}
	set.StringVar(&options.ConfigPath, "config", configPath, "代理配置文件路径")
	set.StringVar(&options.Harness, "harness", "", "Hook 来源")
	set.StringVar(&options.Event, "event", "", "Hook 事件名")
	set.StringVar(&options.SocketPath, "socket", "", "本机端点路径")
	set.Bool("vibe-agent-managed", false, "标识安装器生成的 Hook")
	if err := parseFlags(set, args); err != nil {
		input = strings.NewReader("")
	}
	agent.RunHook(context.Background(), options, input, output)
}

func harnessPaths(set *flag.FlagSet, codex, gemini, claude *string) {
	set.StringVar(codex, "codex-dir", "", "Codex 配置目录")
	set.StringVar(gemini, "gemini-dir", "", "Antigravity 配置目录")
	set.StringVar(claude, "claude-dir", "", "Claude Code 配置目录")
}

func runManageHooks(command string, args []string, configPath string, output, stderr io.Writer) error {
	set := flags(command, stderr)
	options := agent.InstallOptions{ConfigPath: configPath}
	set.Usage = func() {
		fmt.Fprintf(stderr, "用法  vibe-agent %s <codex|antigravity|claude|--all> [选项]\n", command)
		set.PrintDefaults()
	}
	harnessPaths(set, &options.CodexDir, &options.GeminiDir, &options.ClaudeDir)
	set.BoolVar(&options.JSON, "json", false, "输出 JSON")
	var all bool
	if command == "install" {
		set.BoolVar(&all, "all", false, "安装 Codex、Antigravity 和 Claude Code CLI 的托管 Hook")
		set.BoolVar(&options.EnableCodexFeature, "enable-codex-feature", false, "在 Codex 的 config.toml 中自动启用 hooks")
		set.StringVar(&options.Binary, "binary", "", "Hook 使用的 vibe-agent 路径")
		set.StringVar(&options.SocketPath, "socket", "", "本机端点路径")
		set.StringVar(&options.ConfigPath, "config", configPath, "代理配置文件路径")
	} else {
		set.BoolVar(&all, "all", false, "卸载 Codex、Antigravity 和 Claude Code CLI 的托管 Hook")
	}
	// 分段解析，让安装目标和选项可以交错书写。
	for len(args) > 0 {
		if err := set.Parse(args); err != nil {
			return err
		}
		args = set.Args()
		if len(args) == 0 {
			break
		}
		switch args[0] {
		case agent.Codex:
			options.Codex = true
		case agent.Antigravity:
			options.Antigravity = true
		case agent.Claude:
			options.Claude = true
		default:
			return fmt.Errorf("未知 Hook 目标，请指定 codex、antigravity、claude 或 --all")
		}
		args = args[1:]
	}
	options.Codex = options.Codex || all
	options.Antigravity = options.Antigravity || all
	options.Claude = options.Claude || all
	action := agent.Install
	if command == "uninstall" {
		action = agent.Uninstall
	}
	if err := action(options, output); err != nil {
		if options.JSON {
			return writeJSONError(output, err)
		}
		return err
	}
	return nil
}

func runInspect(args []string, configPath string, output, stderr io.Writer) error {
	set := flags("inspect", stderr)
	var options agent.InspectOptions
	harnessPaths(set, &options.CodexDir, &options.GeminiDir, &options.ClaudeDir)
	set.StringVar(&options.Binary, "binary", "", "用于检查 Hook 路径的可执行文件")
	set.StringVar(&options.ConfigPath, "config", configPath, "代理配置文件路径")
	set.StringVar(&options.DSHSessionsDir, "dsh-sessions-dir", "", "DeepSeek Harness 会话目录")
	set.Bool("json", true, "输出 JSON")
	if err := parseFlags(set, args); err != nil {
		return err
	}
	result, err := agent.Inspect(context.Background(), options)
	if err != nil {
		return writeJSONError(output, err)
	}
	return json.NewEncoder(output).Encode(result)
}

func runPrintHooks(args []string, configPath string, output, stderr io.Writer) error {
	set := flags("print-hooks", stderr)
	set.Usage = func() {
		fmt.Fprintln(stderr, "用法  vibe-agent print-hooks <codex|antigravity|claude> [选项]")
		set.PrintDefaults()
	}
	options := agent.PrintHooksOptions{ConfigPath: configPath}
	set.StringVar(&options.Binary, "binary", "", "Hook 使用的 vibe-agent 路径")
	set.StringVar(&options.SocketPath, "socket", "", "目标系统的本机端点路径")
	set.StringVar(&options.ConfigPath, "config", configPath, "读取指定代理配置文件中的端点路径")
	set.StringVar(&options.OS, "os", "", "目标系统 windows、darwin 或 linux，默认当前系统")
	if err := set.Parse(args); err != nil {
		return err
	}
	args = set.Args()
	if len(args) == 0 {
		return fmt.Errorf("请为 print-hooks 指定 codex、antigravity 或 claude")
	}
	options.Harness = args[0]
	if err := parseFlags(set, args[1:]); err != nil {
		return err
	}
	return agent.WriteHooks(output, options)
}

func runStatus[T any](command string, args []string, configPath string, output, stderr io.Writer,
	query func(context.Context, string) (T, error), write func(io.Writer, T) error) error {
	set := flags(command, stderr)
	set.StringVar(&configPath, "config", configPath, "代理配置文件路径")
	socket := set.String("socket", "", "本机端点路径")
	asJSON := set.Bool("json", false, "输出 JSON")
	if err := parseFlags(set, args); err != nil {
		return err
	}
	path, err := agent.ResolveSocket(configPath, *socket)
	if err != nil {
		return err
	}
	status, err := query(context.Background(), path)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(output).Encode(status)
	}
	return write(output, status)
}

func runPlist(args []string, configPath string, output, stderr io.Writer) error {
	set := flags("launchd-plist", stderr)
	var options agent.LaunchdOptions
	set.StringVar(&options.ConfigPath, "config", configPath, "代理配置文件路径")
	set.StringVar(&options.Label, "label", agent.DefaultLaunchdLabel, "LaunchAgent 标签")
	set.StringVar(&options.Binary, "binary", "", "LaunchAgent 的 vibe-agent 路径")
	set.StringVar(&options.LogDir, "log-dir", "", "日志目录")
	if err := parseFlags(set, args); err != nil {
		return err
	}
	return agent.WriteLaunchdPlist(output, options)
}

func flags(name string, output io.Writer) *flag.FlagSet {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(output)
	set.Usage = func() {
		fmt.Fprintf(output, "用法  vibe-agent %s [选项]\n", name)
		set.PrintDefaults()
	}
	return set
}

func parseFlags(set *flag.FlagSet, args []string) error {
	if err := set.Parse(args); err != nil {
		return err
	}
	if set.NArg() > 0 {
		return fmt.Errorf("%s 不接受位置参数", set.Name())
	}
	return nil
}

func usage(output io.Writer) {
	fmt.Fprintln(output, `用法  vibe-agent [--config 路径] <子命令> [选项]
  daemon         启动本机代理
  hook           转发 Harness Hook 事件
  config-save    从标准输入合并并保存配置（需 --stdin-json）
  test-connection 探测中转服务上报接口
  install        安装 codex、antigravity、claude 或 --all
  uninstall      卸载 codex、antigravity、claude 或 --all
  inspect        检查代理配置、本机端点和 Harness 安装状态
  print-hooks    输出 codex、antigravity 或 claude 的 Hook 配置
  status         查询本机代理状态
  antigravity-sync [--json] [--socket 路径]  立即同步 Antigravity 余量
  launchd-plist  输出 macOS LaunchAgent 配置
  version        输出版本号，也可使用 --version 或 -version`)
}

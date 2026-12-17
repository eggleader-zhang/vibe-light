package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"home-hub-cloud/agent/internal/agent"
)

func TestVersion(t *testing.T) {
	for _, command := range []string{"version", "--version", "-version"} {
		t.Run(command, func(t *testing.T) {
			var output, stderr bytes.Buffer
			if err := run([]string{command}, nil, &output, &stderr); err != nil || output.String() != version+"\n" || stderr.Len() != 0 {
				t.Fatalf("版本输出 %q，标准错误 %q，错误 %v", output.String(), stderr.String(), err)
			}
		})
	}
	if err := run([]string{"version", "多余参数"}, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("版本子命令接受了额外参数")
	}
}

func TestDaemonDSHDirectoryFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"dshSessionsDir":"配置目录"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIBE_DSH_SESSIONS_DIR", "环境目录")
	for _, test := range []struct {
		args []string
		want string
	}{
		{nil, "环境目录"},
		{[]string{"--dsh-sessions-dir", "自定义目录"}, "自定义目录"},
		{[]string{"--dsh-sessions-dir=off"}, "off"},
		{[]string{"--dsh-sessions-dir="}, ""},
	} {
		config, err := loadDaemonConfig(test.args, path, io.Discard)
		if err != nil || config.DSHSessionsDir != test.want {
			t.Errorf("参数 %q 解析出目录 %q，期望 %q，错误 %v", test.args, config.DSHSessionsDir, test.want, err)
		}
	}
	var stderr bytes.Buffer
	if err := run([]string{"daemon", "--help"}, nil, io.Discard, &stderr); !errors.Is(err, flag.ErrHelp) || !strings.Contains(stderr.String(), "-dsh-sessions-dir") {
		t.Fatalf("daemon 帮助缺少 dsh 目录选项，错误 %v，输出 %q", err, stderr.String())
	}
}

func TestDSHHookCommand(t *testing.T) {
	input := strings.NewReader(`{"session_id":"桥接会话","hook_event_name":"UserPromptSubmit","prompt":"仅本地提示"}`)
	var output, stderr bytes.Buffer
	err := run([]string{"hook", "--harness", "dsh", "--socket", filepath.Join(t.TempDir(), "s")}, input, &output, &stderr)
	if err != nil || input.Len() != 0 || output.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("dsh Hook 未静默读取输入，剩余 %d 字节，错误 %v，输出 %q %q", input.Len(), err, output.String(), stderr.String())
	}
}

func TestDaemonAgyFlags(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.json")
	if err := os.WriteFile(path, []byte(`{"agyBinPath":"file-agy","agyProxyUrl":"http://file-proxy"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIBE_AGY_BIN_PATH", "env-agy")
	t.Setenv("VIBE_AGY_PROXY_URL", "http://env-proxy")
	t.Setenv("VIBE_ANTIGRAVITY_USAGE_ENABLED", " 1 ")
	for _, tc := range []struct {
		args       []string
		bin, proxy string
	}{
		{nil, "env-agy", "http://env-proxy"},
		{[]string{"--agy-bin", "自定义 agy", "--agy-proxy-url=http://user:private@proxy:8888"}, "自定义 agy", "http://user:private@proxy:8888"},
		{[]string{"--agy-bin=", "--agy-proxy-url="}, "", ""},
	} {
		var stderr bytes.Buffer
		cfg, err := loadDaemonConfig(tc.args, path, &stderr)
		if err != nil || stderr.Len() > 0 || cfg.AntigravityUsageEnabled == nil || !*cfg.AntigravityUsageEnabled ||
			cfg.AgyBinPath != tc.bin || cfg.AgyProxyURL != tc.proxy {
			t.Error("命令行未覆盖 agy 环境变量，或输出了配置值")
		}
	}
	var stderr bytes.Buffer
	if err := run([]string{"daemon", "--agy-proxy-url=http://user:private@proxy", "--help"}, nil, io.Discard, &stderr); !errors.Is(err, flag.ErrHelp) || !strings.Contains(stderr.String(), "-agy-bin") ||
		!strings.Contains(stderr.String(), "-agy-proxy-url") || strings.Contains(stderr.String(), "private") {
		t.Fatal("daemon 帮助缺少 agy 选项或泄露了代理凭据")
	}
}

func TestAntigravitySyncCommand(t *testing.T) {
	const command = "antigravity-sync"
	if !strings.Contains(agentOutput(t), command) {
		t.Fatal("根帮助缺少余量同步子命令")
	}
	var stderr bytes.Buffer
	if err := run([]string{command, "--help"}, nil, io.Discard, &stderr); !errors.Is(err, flag.ErrHelp) ||
		!strings.Contains(stderr.String(), command) || !strings.Contains(stderr.String(), "-json") || !strings.Contains(stderr.String(), "-socket") {
		t.Fatal("余量同步帮助有误")
	}
	socket := filepath.Join(t.TempDir(), "daemon.sock")
	if err := run([]string{command, "--socket", socket, "--json"}, nil, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "本机") {
		t.Fatal("本机代理未运行时未返回端点错误")
	}
	if err := run([]string{command, "额外参数"}, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("接受了额外的位置参数")
	}
	want := agent.AntigravityStatus{Enabled: true, CLIInstalled: true, VersionSupported: true, AuthStatus: "signed_in",
		AccountEmail: "dev@example.org", AccountID: "a", Matched: true, LastSuccessAt: 1797428400}
	for _, asJSON := range []bool{true, false} {
		args := []string{"--socket", socket}
		if asJSON {
			args = append(args, "--json")
		}
		queries := 0
		query := func(_ context.Context, path string) (agent.AntigravityStatus, error) {
			queries++
			if path != socket {
				t.Error("没有使用指定的本机端点")
			}
			return want, nil
		}
		var output bytes.Buffer
		if err := runStatus(command, args, "", &output, io.Discard, query, agent.WriteAntigravityStatus); err != nil || queries != 1 {
			t.Fatalf("手动刷新未成功执行一次：%v", err)
		}
		if asJSON {
			var got agent.AntigravityStatus
			if json.Unmarshal(output.Bytes(), &got) != nil || got != want {
				t.Error("余量同步 JSON 输出未返回完整结果")
			}
		} else if !strings.Contains(output.String(), "Antigravity 余量同步") || !strings.Contains(output.String(), want.AccountEmail) {
			t.Error("余量同步表格缺少登录信息")
		}
	}
}

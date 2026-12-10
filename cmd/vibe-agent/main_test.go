package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

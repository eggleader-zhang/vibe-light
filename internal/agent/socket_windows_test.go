//go:build windows

package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsDefaultEndpointPath(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("APPDATA", configDir)
	if got, want := DefaultConfig().SocketPath, filepath.Join(configDir, "vibe-agent", "daemon.addr"); got != want {
		t.Fatalf("默认端点 %q，期望 %q", got, want)
	}
	t.Setenv("APPDATA", "")
	if got, want := DefaultConfig().SocketPath, filepath.Join(os.TempDir(), "vibe-agent", "daemon.addr"); got != want {
		t.Fatalf("回退端点 %q，期望 %q", got, want)
	}
}

func TestWindowsEndpointLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "本机 代理", "daemon.addr")
	listener, err := listenLocal(path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := openLocalClient(path)
	if err != nil {
		t.Fatal(err)
	}
	if client.baseURL != "http://"+listener.Addr().String() || !strings.HasPrefix(client.baseURL, "http://127.0.0.1:") || client.token != listener.token {
		t.Fatal("读取的端点与正在监听的端点不一致")
	}
	if _, err := listenLocal(path); err == nil {
		t.Fatal("覆盖了运行中的端点文件")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("关闭监听器后端点文件仍存在，错误 %v", err)
	}
	writeTestFile(t, path, "保留我")
	if _, err := listenLocal(path); err == nil || string(readTestFile(t, path)) != "保留我" {
		t.Fatal("误清理了端点路径上的普通文件")
	}
}

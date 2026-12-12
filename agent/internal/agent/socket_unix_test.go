//go:build !windows

package agent

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestSocketKeepsExistingFiles(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "s")
	writeTestFile(t, socket, "保留我")
	if _, err := listenLocal(socket); err == nil || string(readTestFile(t, socket)) != "保留我" {
		t.Fatal("误清理了 Socket 路径上的普通文件")
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(socket, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := listenLocal(alias); err == nil {
		t.Fatal("允许使用符号链接作为 Socket")
	}
}

func TestSocketLifecycle(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("执行环境禁止绑定真实 Unix Socket：%v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	listener, err := listenLocal(socket)
	if err != nil {
		t.Fatalf("无法接管失效 Socket：%v", err)
	}
	defer listener.Close()
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
		t.Fatalf("Socket 模式有误，得到 %v，错误 %v", info, err)
	}
	if _, err := listenLocal(socket); err == nil {
		t.Fatal("覆盖了正在运行的 Socket")
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("退出后 Socket 仍存在，错误 %v", err)
	}
}

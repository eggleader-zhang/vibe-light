//go:build !windows

package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"
)

const DefaultSocket = "/tmp/vibe-agent.sock"

func defaultSocketPath() string { return DefaultSocket }

func openLocalClient(socket string) (*localClient, error) {
	var dialer net.Dialer
	return newLocalClient("http://vibe-agent", "", func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", socket)
	}), nil
}

func listenLocal(path string) (*localListener, error) {
	if err := clearStaleSocket(path); err != nil {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("监听 Unix Socket 失败：%w", err)
	}
	// 关闭监听器后只移除本次绑定的文件，避免误删后来启动的监听器。
	listener.SetUnlinkOnClose(false)
	bound, err := os.Lstat(path)
	if err != nil {
		listener.Close()
		return nil, fmt.Errorf("检查 Unix Socket 失败：%w", err)
	}
	if bound.Mode()&os.ModeSocket == 0 {
		listener.Close()
		return nil, fmt.Errorf("Unix Socket %s 在绑定期间被替换", path)
	}
	local := &localListener{Listener: listener, cleanup: func() error {
		if current, err := os.Lstat(path); err == nil && current.Mode()&os.ModeSocket != 0 && os.SameFile(bound, current) {
			_ = os.Remove(path)
		}
		return nil
	}}
	if err := os.Chmod(path, 0600); err != nil {
		_ = local.Close()
		return nil, fmt.Errorf("设置 Unix Socket 权限失败：%w", err)
	}
	return local, nil
}

func clearStaleSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("检查现有 Unix Socket 失败：%w", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if info.Mode()&os.ModeSocket == 0 || !ok || stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("Unix Socket 路径 %s 已被占用且无法安全清理", path)
	}
	connection, err := net.DialTimeout("unix", path, 150*time.Millisecond)
	if err == nil {
		connection.Close()
		return fmt.Errorf("Unix Socket %s 已有运行中的监听器", path)
	}
	if !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("无法确认 Unix Socket 已失效：%w", err)
	}
	current, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("复查 Unix Socket 失败：%w", err)
	}
	if !os.SameFile(info, current) {
		return fmt.Errorf("Unix Socket %s 在检查期间已变化", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("清理失效 Unix Socket 失败：%w", err)
	}
	return nil
}

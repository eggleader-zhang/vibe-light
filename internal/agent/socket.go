package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"
)

const localBaseURL = "http://vibe-agent"

func localClient(socket string) *http.Client {
	var dialer net.Dialer
	return &http.Client{
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func listenUnix(path string) (*net.UnixListener, func(), error) {
	if err := clearStaleSocket(path); err != nil {
		return nil, nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, nil, fmt.Errorf("监听 Unix Socket 失败：%w", err)
	}
	// 关闭监听器后只移除本次绑定的文件，避免误删后来启动的监听器。
	listener.SetUnlinkOnClose(false)
	bound, err := os.Lstat(path)
	if err != nil {
		listener.Close()
		return nil, nil, fmt.Errorf("检查 Unix Socket 失败：%w", err)
	}
	if bound.Mode()&os.ModeSocket == 0 {
		listener.Close()
		return nil, nil, fmt.Errorf("Unix Socket %s 在绑定期间被替换", path)
	}
	cleanup := func() {
		_ = listener.Close()
		if current, err := os.Lstat(path); err == nil && current.Mode()&os.ModeSocket != 0 && os.SameFile(bound, current) {
			_ = os.Remove(path)
		}
	}
	if err := os.Chmod(path, 0600); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("设置 Unix Socket 权限失败：%w", err)
	}
	return listener, cleanup, nil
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

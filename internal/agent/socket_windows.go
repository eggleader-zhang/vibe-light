//go:build windows

package agent

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func defaultSocketPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "vibe-agent", "daemon.addr")
}

func listenLocal(path string) (*localListener, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("监听本机 TCP 失败：%w", err)
	}
	endpoint := newLocalEndpoint(listener.Addr().String())
	file, err := createEndpointFile(path)
	if err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("创建本机端点文件失败 %s：%w", path, err)
	}
	local := &localListener{Listener: listener, token: endpoint.Token, cleanup: file.Close}
	if err := endpoint.write(file); err != nil {
		_ = local.Close()
		return nil, fmt.Errorf("写入本机端点文件失败：%w", err)
	}
	return local, nil
}

func createEndpointFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	// 创建时仅授权当前用户，并让系统在最后一个句柄关闭时删除文件。
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return nil, err
	}
	security := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	security.Length = uint32(unsafe.Sizeof(security))
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE|windows.DELETE, windows.FILE_SHARE_READ,
		&security, windows.CREATE_NEW, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

func openLocalClient(path string) (*localClient, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// 读句柄共享现有句柄的写入和删除权限，且只读取端点文件本身。
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, fmt.Errorf("打开本机端点文件 %s 失败：%w", path, err)
	}
	file := os.NewFile(uintptr(handle), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("检查本机端点文件失败：%w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("本机端点路径 %s 不是常规文件", path)
	}
	endpoint, err := readLocalEndpoint(file)
	if err != nil {
		return nil, fmt.Errorf("读取本机端点文件 %s 失败：%w", path, err)
	}
	return newLocalClient("http://"+endpoint.Address, endpoint.Token, nil), nil
}

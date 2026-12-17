//go:build windows

package agent

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func hideCommandWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// 在 Windows 11/Windows Terminal 下，无控制台的父进程启动控制台子进程时，
	// 仅设置 HideWindow 仍可能闪窗，因此同时设置 CREATE_NO_WINDOW。
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

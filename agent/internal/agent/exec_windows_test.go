//go:build windows

package agent

import (
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestHideCommandWindowInitializesSysProcAttr(t *testing.T) {
	cmd := &exec.Cmd{}
	hideCommandWindow(cmd)

	if cmd.SysProcAttr == nil {
		t.Fatal("未初始化 SysProcAttr")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Fatal("未设置 HideWindow")
	}
	if cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatal("未设置 CREATE_NO_WINDOW")
	}
}

func TestHideCommandWindowPreservesSysProcAttr(t *testing.T) {
	attr := &syscall.SysProcAttr{
		CreationFlags:    windows.CREATE_NEW_PROCESS_GROUP,
		NoInheritHandles: true,
	}
	cmd := &exec.Cmd{SysProcAttr: attr}
	hideCommandWindow(cmd)

	if cmd.SysProcAttr != attr {
		t.Fatal("替换了已有的 SysProcAttr")
	}
	if !attr.HideWindow {
		t.Fatal("未设置 HideWindow")
	}
	if got, want := attr.CreationFlags, uint32(windows.CREATE_NEW_PROCESS_GROUP|windows.CREATE_NO_WINDOW); got != want {
		t.Fatalf("进程创建标志为 %#x，期望 %#x", got, want)
	}
	if !attr.NoInheritHandles {
		t.Fatal("未保留 NoInheritHandles")
	}
}

package commands

import (
	"os/exec"
	"syscall"
)

const (
	winDetachedProcess = 0x00000008
	winCreateNoWindow  = 0x08000000
)

// configureDetachedProcess 让后台子进程脱离当前控制台且不创建新窗口。
func configureDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: winCreateNoWindow,
	}
}

// configureDetachedGUIProcess 让 GUI 子进程脱离当前终端，避免混用互斥的创建标志。
func configureDetachedGUIProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: winDetachedProcess,
	}
}

package commands

import (
	"os/exec"
	"syscall"
)

const (
	winDetachedProcess = 0x00000008
	winCreateNoWindow  = 0x08000000
)

// configureDetachedProcess 让后台版本检查子进程脱离当前控制台并隐藏窗口。
func configureDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: winDetachedProcess | winCreateNoWindow,
	}
}

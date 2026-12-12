//go:build !windows

package commands

import (
	"os/exec"
	"syscall"
)

// configureDetachedProcess 让子进程创建独立会话，脱离父进程控制终端。
func configureDetachedProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
}

func configureDetachedGUIProcess(cmd *exec.Cmd) {
	configureDetachedProcess(cmd)
}

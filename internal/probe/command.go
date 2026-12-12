// Package probe 为后台工具探测统一设置窗口与超时行为。
package probe

import (
	"context"
	"os/exec"
	"time"
)

func Command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	// 工具退出后派生进程可能仍握着输出管道。
	cmd.WaitDelay = 200 * time.Millisecond
	hideWindow(cmd)
	return cmd
}

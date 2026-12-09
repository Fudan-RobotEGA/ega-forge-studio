package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
)

// runProcess 在指定目录执行外部命令，直接把输出接到当前终端。
func runProcess(executable string, arguments []string, directory string) error {
	command := exec.Command(executable, arguments...)
	command.Dir = directory
	command.Env = processEnvironment(directory)
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			return fmt.Errorf("%s 退出，code=%d", executable, exitError.ExitCode())
		}
		return fmt.Errorf("无法执行 %s: %w", executable, err)
	}
	return nil
}

// processEnvironment 把外部工具（cmake、ninja、编译器、openocd）的临时目录
// 指到 build/temp。受限终端里的 %TEMP% 可能不可写，编译器建临时文件会直接报
// "Cannot create temporary file ...: Permission denied" 而整个构建失败；build/
// 本来就在工程内、属于可丢弃输出，沙箱和普通终端都写得进去。
// 键名重复时 os/exec 取切片里最后一个，所以追加即可覆盖继承来的值。
func processEnvironment(root string) []string {
	environment := os.Environ()
	temp := filepath.Join(root, "build", "temp")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		return environment
	}
	return append(environment, "TMP="+temp, "TEMP="+temp, "TMPDIR="+temp)
}

// formatOpenOCDProgramCommand 生成 openocd 的 program 命令，路径统一为斜杠。
func formatOpenOCDProgramCommand(artifact string) string {
	return "program {" + strings.ReplaceAll(artifact, "\\", "/") + "} verify reset exit"
}

// projectRoot 返回项目根目录：优先 --root，否则从当前目录向上查找。
func projectRoot(settings *globalOptions) (string, error) {
	if settings.Root != "" {
		return settings.Root, nil
	}
	workingDirectory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return config.FindProjectRoot(workingDirectory)
}

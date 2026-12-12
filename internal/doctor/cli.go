package doctor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"egaforge/studio/internal/probe"
)

// InspectCLI 检查 CMake 实际从 PATH 调用的 ega。Studio 传入空值，单独检查工程门禁。
func InspectCLI(currentVersion string) (Check, string) {
	check := Check{Group: "environment", ID: "cli.path", Status: Error}
	path, err := exec.LookPath("ega")
	if err != nil {
		check.Message, check.Hint = "PATH 中找不到 ega，CMake 将无法调用 CLI", "将 ega 所在目录加入 PATH"
		return check, ""
	}
	check.Path = path
	current, _ := os.Executable()
	a, errA := os.Stat(current)
	b, errB := os.Stat(path)
	version := currentVersion
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		cmd := probe.Command(ctx, path, "version")
		cmd.Env = append(os.Environ(), "EGA_NO_UPDATE_CHECK=1")
		out, err := cmd.Output()
		text, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "EGA Forge Host CLI ")
		fields := strings.Fields(text)
		if err != nil || !ok || len(fields) == 0 {
			check.Message, check.Hint = "无法识别 PATH 中的 ega version 输出", "检查 PATH 中的 ega 安装路径和优先级"
			return check, ""
		}
		version = fields[0]
	} else if currentVersion == "" {
		check.Message = "PATH 中的 ega 指向 Studio，请检查安装路径"
		return check, ""
	}
	check.Status, check.Message = OK, "EGA-CLI "+version
	if currentVersion != "" && strings.TrimPrefix(version, "v") != strings.TrimPrefix(currentVersion, "v") {
		check.Status, check.Message = Warn, fmt.Sprintf("PATH 中的 ega 版本 %s 与当前版本 %s 不一致", version, currentVersion)
		check.Hint = "检查 PATH 中的 ega 安装路径和优先级"
	}
	return check, version
}

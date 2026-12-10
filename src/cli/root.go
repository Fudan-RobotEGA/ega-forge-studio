// ega 实现 EGA Forge 命令行入口。
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"egaforge/studio/src/cli/commands"
	"egaforge/studio/src/cli/utils"
)

// Version 由构建期注入：go build -ldflags "-X main.Version=<VERSION>".
var Version = "0.1.2-dev"

// Execute 运行 CLI，返回进程退出码。
func Execute() int {
	settings := &utils.Options{}
	executed, err := newRootCommand(settings).ExecuteC()
	if err != nil {
		fmt.Fprintln(os.Stderr, utils.FormatStatus("ERROR", err.Error()))
		return 1
	}
	checkForUpdateAfterCommand(settings, executed)
	return 0
}

// checkForUpdateAfterCommand 在命令正常结束后检查新版本；检查是提示性的，失败即忽略。
func checkForUpdateAfterCommand(settings *utils.Options, executed *cobra.Command) {
	if settings.SkipUpdateCheck || os.Getenv("EGA_NO_UPDATE_CHECK") == "1" {
		return
	}
	// 输出被重定向时没人看到提示（CI、脚本、GUI 采集日志），不值得为它等网络。
	if !utils.StdoutIsTTY() {
		return
	}
	if executed != nil {
		switch executed.Name() {
		case "update", "help", "completion":
			return
		}
	}
	root, err := utils.ProjectRoot(settings)
	if err != nil {
		return
	}
	commands.CheckForUpdate(root, Version)
}

func newRootCommand(settings *utils.Options) *cobra.Command {
	root := &cobra.Command{
		Use:           "ega",
		Short:         "EGA Forge 项目配置、固件和 Debug 工具",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&settings.Root, "root", "", "项目根目录；默认从当前目录向上查找")
	root.PersistentFlags().StringVar(&settings.Target, "target", "robot", "默认配置目标")
	root.PersistentFlags().StringVar(&settings.Format, "format", "human", "输出格式：human、json 或 jsonl")
	root.PersistentFlags().BoolVar(&settings.SkipUpdateCheck, "no-update-check", false, "本次跳过版本检查")
	root.AddCommand(
		commands.NewVersionCommand(Version),
		commands.NewUpdateCommand(settings, Version),
		commands.NewConfigCommand(settings),
		commands.NewGeneratedCommand(settings),
		commands.NewDeviceCommand(settings),
		commands.NewDebugCommand(settings),
		commands.NewVarCommand(settings),
		commands.NewBenchCommand(settings, Version),
		commands.NewFirmwareCommand(settings),
		commands.NewDoctorCommand(settings),
	)
	return root
}

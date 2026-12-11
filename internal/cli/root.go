// Package cli 实现 EGA Forge 命令行的装配与执行。
package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/commands"
	"egaforge/studio/internal/cli/utils"
)

// Execute 运行 CLI，version 为构建版本，返回进程退出码。
func Execute(version string) int {
	utils.CleanupOldExecutable()
	settings := &utils.Options{}
	executed, err := newRootCommand(settings, version).ExecuteC()
	if err != nil {
		fmt.Fprintln(os.Stderr, utils.FormatStatus("ERROR", err.Error()))
		return 1
	}
	checkForUpdateAfterCommand(settings, executed, version)
	return 0
}

// checkForUpdateAfterCommand 在命令正常结束后检查新版本；检查是提示性的，失败即忽略。
func checkForUpdateAfterCommand(settings *utils.Options, executed *cobra.Command, version string) {
	if settings.SkipUpdateCheck || os.Getenv("EGA_NO_UPDATE_CHECK") == "1" {
		return
	}
	// 输出被重定向时没人看到提示（CI、脚本、GUI 采集日志），不值得为它等网络。
	if !utils.StdoutIsTTY() {
		return
	}
	if executed != nil {
		switch executed.Name() {
		case "sync", "update", "help", "completion":
			return
		}
	}
	root, err := utils.ProjectRoot(settings)
	if err != nil {
		return
	}
	commands.CheckForUpdate(root, version)
}

func newRootCommand(settings *utils.Options, version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "ega",
		Short:         "EGA Forge 项目配置、固件和 Debug 工具",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&settings.Root, "root", "", "项目根目录；未指定时依次使用 EGA_ROOT 或从当前目录向上查找")
	root.PersistentFlags().StringVar(&settings.Target, "target", "robot", "默认配置目标")
	root.PersistentFlags().StringVar(&settings.Format, "format", "human", "输出格式：human、json 或 jsonl")
	root.PersistentFlags().BoolVar(&settings.SkipUpdateCheck, "no-update-check", false, "本次跳过版本检查")
	root.AddCommand(
		commands.NewCompletionCommand(),
		commands.NewVersionCommand(version),
		commands.NewUpdateCommand(version),
		commands.NewSyncCommand(settings, version),
		commands.NewConfigCommand(settings),
		commands.NewGeneratedCommand(settings),
		commands.NewDeviceCommand(settings),
		commands.NewDebugCommand(settings),
		commands.NewVarCommand(settings),
		commands.NewBenchCommand(settings, version),
		commands.NewFirmwareCommand(settings),
		commands.NewDoctorCommand(settings),
	)
	root.InitDefaultHelpCmd()
	root.SetUsageTemplate(strings.ReplaceAll(root.UsageTemplate(),
		`Use "{{.CommandPath}} [command] --help" for more information about a command.`,
		`运行 "{{.CommandPath}} [command] --help" 查看命令的详细说明。`))
	localizeHelp(root)
	return root
}

// localizeHelp 保留 Cobra 的帮助行为，仅替换命令和选项的说明。
func localizeHelp(command *cobra.Command) {
	command.InitDefaultHelpFlag()
	command.Flags().Lookup("help").Usage = "帮助信息"
	if command.Name() == "help" {
		command.Short = "显示命令的帮助信息"
		command.Long = "显示任意命令的帮助信息。\n运行 ega help [command] 查看指定命令的详细说明。"
	}
	for _, child := range command.Commands() {
		localizeHelp(child)
	}
}

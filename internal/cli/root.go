// Package cli 实现 EGA Forge 命令行的装配与执行。
package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/commands"
	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/update"
)

// Execute 运行 CLI，version 为构建版本，返回进程退出码。
func Execute(version string) int {
	settings := &utils.Options{}
	root := newRootCommand(settings, version)
	root.PersistentPreRun = func(cmd *cobra.Command, _ []string) {
		// 只读命令和 init 的目录预检不触发清理。
		switch cmd.Name() {
		case "doctor", "version", "init", "__check-update":
			return
		}
		update.CleanupOldExecutable()
	}
	executed, err := root.ExecuteC()
	if err != nil {
		fmt.Fprintln(os.Stderr, utils.FormatStatus("ERROR", err.Error()))
		return 1
	}
	checkForUpdateAfterCommand(settings, executed)
	return 0
}

// checkForUpdateAfterCommand 在命令正常结束后只读本地缓存输出更新提示，
// 缓存过期时拉起脱离后台进程异步刷新，前台零阻塞。
func checkForUpdateAfterCommand(settings *utils.Options, executed *cobra.Command) {
	if settings.SkipUpdateCheck || os.Getenv("EGA_NO_UPDATE_CHECK") == "1" {
		return
	}
	// 输出被重定向时没人看到提示（CI、脚本、GUI 采集日志），不触发提示与后台刷新。
	if !utils.StdoutIsTTY() {
		return
	}
	if executed != nil {
		switch executed.Name() {
		case "studio", "sync", "update", "migrate", "init", "help", "completion", "doctor", "version", "__check-update":
			return
		}
	}
	root, _ := utils.ProjectRoot(settings)
	commands.NotifyAndRefreshUpdates(commands.UpdateCheckOptions{
		CLIVersion:  settings.CLIVersion,
		ProjectRoot: root,
	})
}

func newRootCommand(settings *utils.Options, version string) *cobra.Command {
	settings.CLIVersion = version
	root := &cobra.Command{
		Use:           "ega",
		Short:         "EGA-Forge 项目配置、固件和 Debug 工具",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&settings.Root, "root", "", "项目根目录；默认从当前目录向上查找")
	root.PersistentFlags().StringVar(&settings.Target, "target", "", "配置目标；默认读取 egaproject.toml 中的 [targets].default")
	root.PersistentFlags().StringVar(&settings.Format, "format", "human", "输出格式：human、json 或 jsonl")
	root.PersistentFlags().BoolVar(&settings.SkipUpdateCheck, "no-update-check", false, "本次跳过版本检查")
	root.AddCommand(
		commands.NewCompletionCommand(),
		commands.NewVersionCommand(version),
		commands.NewStudioCommand(settings),
		commands.NewUpdateCommand(version),
		commands.NewInitCommand(settings),
		commands.NewSyncCommand(settings),
		commands.NewMigrateCommand(settings),
		commands.NewConfigCommand(settings),
		commands.NewDeviceCommand(settings),
		commands.NewDebugCommand(settings),
		commands.NewVarCommand(settings),
		commands.NewBenchCommand(settings, version),
		commands.NewFirmwareCommand(settings),
		commands.NewDoctorCommand(settings),
		commands.NewBackgroundUpdateCheckCommand(),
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

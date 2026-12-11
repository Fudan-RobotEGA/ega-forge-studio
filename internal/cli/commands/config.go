package commands

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
)

// NewConfigCommand 创建配置检查、生成与维护命令组。
func NewConfigCommand(settings *utils.Options) *cobra.Command {
	configCommand := &cobra.Command{
		Use:   "config",
		Short: "检查、生成和维护项目 YAML 配置",
	}
	configCommand.AddCommand(
		&cobra.Command{
			Use:   "check [target]",
			Short: "校验目标配置并报告字段错误",
			RunE: func(_ *cobra.Command, args []string) error {
				return runConfigCheck(settings, targetFrom(settings, args))
			},
		},
		&cobra.Command{
			Use:   "show [target]",
			Short: "显示目标配置和校验状态",
			RunE: func(_ *cobra.Command, args []string) error {
				return runConfigShow(settings, targetFrom(settings, args))
			},
		},
		newConfigGenerateCommand(settings),
		newConfigOverrideCommand(settings, false),
		newConfigOverrideCommand(settings, true),
	)
	return configCommand
}

func targetFrom(settings *utils.Options, args []string) string {
	if len(args) > 0 && args[0] != "" {
		return args[0]
	}
	if settings != nil && settings.Target != "" {
		return settings.Target
	}
	return ""
}

func resolveConfig(settings *utils.Options, target string) (*config.Config, error) {
	manifest, err := utils.ProjectManifest(settings)
	if err != nil {
		return nil, err
	}
	return config.LoadFromManifest(manifest, target)
}

func runConfigCheck(settings *utils.Options, target string) error {
	loaded, err := resolveConfig(settings, target)
	if err != nil {
		return err
	}
	problems := config.Validate(loaded)
	// 接线是配置与固件之间的一致性，单独查：Validate 里不放，否则生成器会被自己堵死。
	problems = append(problems, config.CheckFsmWiring(loaded)...)
	if settings.Format != "human" {
		return errors.New("Go 版当前仅支持 --format human；json 输出会随 GUI 层补齐")
	}
	if len(problems) == 0 {
		fmt.Println(utils.FormatStatus("OK", "目标 "+loaded.Target+" 配置有效"))
		return nil
	}
	fmt.Println(utils.FormatStatus("ERROR", "目标 "+loaded.Target+" 有 "+strconv.Itoa(len(problems))+" 个配置问题"))
	for _, problem := range problems {
		fmt.Println("  " + problem.Path + ": " + problem.Message)
	}
	return errors.New("配置校验失败")
}

func runConfigShow(settings *utils.Options, target string) error {
	loaded, err := resolveConfig(settings, target)
	if err != nil {
		return err
	}
	problems := config.Validate(loaded)
	status := "OK"
	if len(problems) > 0 {
		status = "WARN"
	}
	fmt.Println(utils.FormatStatus(status, "配置目标 "+loaded.Target))
	fmt.Println("文件：" + loaded.Path)
	fmt.Println("校验问题：" + strconv.Itoa(len(problems)))
	for _, machine := range loaded.FsmMachines() {
		fmt.Println("状态机 " + machine.Name + "：" +
			strconv.Itoa(len(machine.States)) + " 个状态 / " +
			strconv.Itoa(len(machine.Edges)) + " 条边")
		for _, warning := range machine.Warnings {
			fmt.Println("  ! " + warning)
		}
	}
	return nil
}

func newConfigGenerateCommand(settings *utils.Options) *cobra.Command {
	var all bool
	var check bool
	command := &cobra.Command{
		Use:   "generate [target]",
		Short: "根据 YAML 生成头文件；--check 仅校验一致性，--all 处理全部目标",
		RunE: func(_ *cobra.Command, args []string) error {
			if settings.Format != "human" {
				return errors.New("Go 版当前仅支持 --format human")
			}
			manifest, err := utils.ProjectManifest(settings)
			if err != nil {
				return err
			}
			targets := []string{targetFrom(settings, args)}
			if all {
				targets = manifest.TargetNames()
			}
			if check {
				return runConfigGenerateCheck(manifest, targets, all)
			}
			generated := make([]string, 0, 16)
			removed := make([]string, 0, 4)
			for _, target := range targets {
				loaded, err := config.LoadFromManifest(manifest, target)
				if err != nil {
					return err
				}
				// 接线与配置对不上就别生成：状态机没有那三行就永远不跑，固件照编
				// 照跑，看起来一切正常。这里拦下来，错在配置阶段而不是固件里。
				// 只查接线三行：动作类骨架正是生成器自己要补的东西。
				if problems := config.CheckFsmSourceWiring(loaded); len(problems) > 0 {
					messages := make([]string, 0, len(problems))
					for _, problem := range problems {
						messages = append(messages, problem.Message)
					}
					return errors.New("状态机接线与配置对不上，先改应用源文件再生成:\n- " +
						strings.Join(messages, "\n- "))
				}
				result, err := config.Generate(loaded, true)
				if err != nil {
					return err
				}
				generated = append(generated, result.Files...)
				generated = append(generated, result.Scaffolded...)
				removed = append(removed, result.Removed...)
			}
			if len(generated) == 0 && len(removed) == 0 {
				fmt.Println(utils.FormatStatus("OK", "生成文件已是最新"))
				return nil
			}
			if len(generated) > 0 {
				fmt.Println(utils.FormatStatus("OK", "已生成 "+strconv.Itoa(len(generated))+" 个文件"))
				for _, path := range generated {
					fmt.Println("  " + path)
				}
			}
			if len(removed) > 0 {
				fmt.Println(utils.FormatStatus("OK", "已清理 "+strconv.Itoa(len(removed))+" 个残留文件"))
				for _, path := range removed {
					fmt.Println("  " + path)
				}
			}
			return nil
		},
	}
	command.Flags().BoolVar(&all, "all", false, "处理 egaproject.toml 中声明的全部目标")
	command.Flags().BoolVar(&check, "check", false, "仅检查生成文件是否与配置一致，不写入文件")
	return command
}

func runConfigGenerateCheck(manifest *config.Manifest, targets []string, all bool) error {
	differences := make([]string, 0, 8)
	for _, target := range targets {
		loaded, err := config.LoadFromManifest(manifest, target)
		if err != nil {
			return err
		}
		// Bench 生成目录已移除出库并按需创建：--all 检查时若尚未生成则跳过，显式指定目标时仍严格校验。
		if all && loaded.IsBench() {
			dir := config.GeneratedDir(loaded)
			if _, statErr := os.Stat(dir); errors.Is(statErr, os.ErrNotExist) {
				fmt.Println(utils.FormatStatus("INFO", "跳过尚未生成的 Bench 目标 "+loaded.Target+"（"+dir+" 不存在）"))
				continue
			}
		}
		result, err := config.CheckGenerated(loaded)
		if err != nil {
			return err
		}
		for _, file := range result.Files {
			if file.Status == "ok" {
				continue
			}
			differences = append(differences, loaded.Target+": "+file.Status+" "+file.Path)
		}
	}
	if len(differences) == 0 {
		fmt.Println(utils.FormatStatus("OK", "生成文件与配置一致"))
		return nil
	}
	fmt.Println(utils.FormatStatus("ERROR", "发现 "+strconv.Itoa(len(differences))+" 个生成文件差异"))
	for _, line := range differences {
		fmt.Println("  " + line)
	}
	return errors.New("生成文件与配置不一致")
}

func newConfigOverrideCommand(settings *utils.Options, apply bool) *cobra.Command {
	use := "override-check [target]"
	short := "检查 CubeMX 覆盖项并报出每个覆盖项的状态"
	if apply {
		use = "override-apply [target]"
		short = "应用配置声明的 CubeMX 覆盖项"
	}
	return &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(_ *cobra.Command, args []string) error {
			loaded, err := resolveConfig(settings, targetFrom(settings, args))
			if err != nil {
				return err
			}
			if apply {
				changed, applyErr := config.ApplyOverrides(loaded)
				if applyErr != nil {
					return applyErr
				}
				if len(changed) == 0 {
					fmt.Println(utils.FormatStatus("OK", "没有需要修改的覆盖项"))
					return nil
				}
				for _, path := range changed {
					fmt.Println("  " + path)
				}
				return nil
			}
			problems := config.CheckOverrides(loaded)
			if len(problems) > 0 {
				for _, problem := range problems {
					fmt.Println("  " + problem)
				}
				return errors.New("覆盖项检查失败")
			}
			// 值对不对是给人看的：状态列出来，由人决定要不要应用。
			for _, status := range config.OverrideStatuses(loaded) {
				switch {
				case status.Applied:
					fmt.Println("  [已应用] " + status.Name + " = " + status.Declared)
				case status.AtBase:
					fmt.Println("  [待应用] " + status.Name + " = " + status.Base +
						" → " + status.Declared)
				default:
					fmt.Println("  [当前值不同] " + status.Name + " = " + status.Current +
						" → " + status.Declared)
				}
			}
			fmt.Println(utils.FormatStatus("OK", "覆盖项检查通过"))
			return nil
		},
	}
}

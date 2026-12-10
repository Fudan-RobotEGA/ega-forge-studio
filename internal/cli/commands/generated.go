package commands

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
)

// NewGeneratedCommand 创建生成文件一致性检查命令组。
func NewGeneratedCommand(settings *utils.Options) *cobra.Command {
	generatedCommand := &cobra.Command{
		Use:   "generated",
		Short: "检查配置生成文件是否与当前配置一致",
	}
	var all bool
	check := &cobra.Command{
		Use:   "check [target]",
		Short: "检查跟踪的生成文件是否需要重新生成",
		RunE: func(_ *cobra.Command, args []string) error {
			if settings.Format != "human" {
				return errors.New("Go 版当前仅支持 --format human")
			}
			targets := []string{targetFrom(settings, args)}
			if all {
				targets = []string{"robot", "test"}
			}
			differences := make([]string, 0, 8)
			for _, target := range targets {
				loaded, err := resolveConfig(settings, target)
				if err != nil {
					return err
				}
				result, err := config.CheckGenerated(loaded)
				if err != nil {
					return err
				}
				for _, file := range result.Files {
					if file.Status == "ok" {
						continue
					}
					differences = append(differences, target+": "+file.Status+" "+file.Path)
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
		},
	}
	check.Flags().BoolVar(&all, "all", false, "检查全部目标")
	generatedCommand.AddCommand(check)
	return generatedCommand
}

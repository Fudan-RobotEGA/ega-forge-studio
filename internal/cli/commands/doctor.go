package commands

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
)

type doctorJSONReport struct {
	ProjectRoot string `json:"projectRoot,omitempty"`
	utils.ToolchainReport
}

// NewDoctorCommand 创建本机工具链依赖检查命令。
func NewDoctorCommand(settings *utils.Options) *cobra.Command {
	var strict bool
	command := &cobra.Command{
		Use:   "doctor",
		Short: "检查本机固件构建、烧录与同步工具链是否可用",
		RunE: func(_ *cobra.Command, _ []string) error {
			root, _ := utils.ProjectRoot(settings)
			report := utils.InspectToolchain()

			if strings.EqualFold(settings.Format, "json") {
				payload, err := json.MarshalIndent(doctorJSONReport{
					ProjectRoot:     root,
					ToolchainReport: report,
				}, "", "  ")
				if err != nil {
					return err
				}
				fmt.Println(string(payload))
			} else {
				printDoctorHumanReport(root, report)
			}

			if strict && !report.BuildReady {
				return fmt.Errorf("固件构建必需工具未就绪")
			}
			return nil
		},
	}
	command.Flags().BoolVar(&strict, "strict", false, "构建必需工具缺失或版本过低时返回非零退出码")
	return command
}

func printDoctorHumanReport(root string, report utils.ToolchainReport) {
	status := "OK"
	summary := "工具链依赖检查通过"
	switch {
	case !report.BuildReady:
		status = "WARN"
		summary = "缺少固件构建必需工具或版本过低"
	case !report.FlashReady || !report.SyncReady:
		status = "OK"
		summary = "固件构建工具已就绪（部分可选工具未安装）"
	}

	fmt.Println(utils.FormatStatus(status, summary))
	if root != "" {
		fmt.Println("项目：" + root)
	}

	rows := make([][]string, 0, len(report.Tools))
	for _, item := range report.Tools {
		rows = append(rows, []string{
			item.Name,
			utils.ToolCategoryLabel(item.Category),
			doctorToolStateLabel(item),
			doctorToolVersionLabel(item),
			item.Path,
		})
	}
	fmt.Println(utils.FormatTable([]string{"命令", "分组", "状态", "版本", "路径"}, rows))

	if len(report.InstallHints) > 0 {
		fmt.Println("\n安装建议：")
		for _, hint := range report.InstallHints {
			fmt.Println("  " + hint.Scope + "：")
			for _, cmd := range hint.Commands {
				fmt.Println("    " + cmd)
			}
		}
	}
}

func doctorToolStateLabel(item utils.ToolCheck) string {
	switch item.State {
	case utils.ToolStateOK:
		return "可用"
	case utils.ToolStateOutdated:
		return fmt.Sprintf("版本过低（需 >= %s）", item.MinVersion)
	default:
		if item.Required {
			return "缺失"
		}
		return "未安装（可选）"
	}
}

func doctorToolVersionLabel(item utils.ToolCheck) string {
	if item.Version != "" {
		return item.Version
	}
	return "-"
}

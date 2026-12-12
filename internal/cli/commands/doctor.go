package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/doctor"
)

type doctorSummary struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Skipped  int `json:"skipped"`
}

type doctorJSONReport struct {
	ProjectRoot string `json:"projectRoot,omitempty"`
	*doctor.ToolchainReport
	CLI     *doctor.Check  `json:"cli,omitempty"`
	Project *doctor.Report `json:"project,omitempty"`
	Summary doctorSummary  `json:"summary"`
}

func (r *doctorJSONReport) summarize() {
	var s doctorSummary
	count := func(status doctor.Status) {
		switch status {
		case doctor.Error:
			s.Errors++
		case doctor.Warn:
			s.Warnings++
		case doctor.Skip:
			s.Skipped++
		}
	}
	if r.ToolchainReport != nil {
		for _, item := range r.Tools {
			if item.State != doctor.ToolStateOK {
				if item.Required {
					s.Errors++
				} else {
					s.Warnings++
				}
			}
		}
		if r.CLI != nil {
			count(r.CLI.Status)
		}
	}
	if r.Project != nil {
		r.ProjectRoot = r.Project.Root
		for _, item := range r.Project.Checks {
			count(item.Status)
		}
	}
	r.Summary = s
}

// NewDoctorCommand 只读检查本机开发环境和 Forge 工程。
func NewDoctorCommand(settings *utils.Options) *cobra.Command {
	var strict, envOnly, projectOnly, all, verbose bool
	command := &cobra.Command{
		Use:   "doctor",
		Short: "离线检查本机工具链、工程清单、构建目标与代码一致性",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			format := strings.ToLower(settings.Format)
			if format != "" && format != "human" && format != "json" {
				return errors.New("doctor 支持 --format human 或 json")
			}
			if envOnly && (projectOnly || all || settings.Target != "") {
				return errors.New("--env-only 与 --project-only、--target、--all-targets 互斥")
			}
			if all && settings.Target != "" {
				return errors.New("--target 与 --all-targets 互斥")
			}
			var report doctorJSONReport
			if !projectOnly {
				tools := doctor.InspectToolchain()
				report.ToolchainReport = &tools
				cli, _ := doctor.InspectCLI(settings.CLIVersion)
				report.CLI = &cli
				if report.CLI.Status == doctor.Error {
					tools.BuildReady = false
				}
			}
			if !envOnly {
				root := strings.TrimSpace(settings.Root)
				if root == "" {
					root = strings.TrimSpace(os.Getenv("EGA_ROOT"))
				}
				report.Project = doctor.Inspect(doctor.Options{
					Root: root, CLIVersion: settings.CLIVersion, Target: settings.Target,
					AllTargets: all, Required: projectOnly,
				})
			}
			report.summarize()
			if format == "json" {
				encoder := json.NewEncoder(cmd.OutOrStdout())
				encoder.SetIndent("", "  ")
				if err := encoder.Encode(report); err != nil {
					return err
				}
			} else {
				printDoctorHumanReport(cmd.OutOrStdout(), report, envOnly, verbose)
			}
			if strict && report.Summary.Errors > 0 {
				return fmt.Errorf("诊断发现 %d 个错误", report.Summary.Errors)
			}
			return nil
		},
	}
	command.Flags().BoolVar(&verbose, "verbose", false, "展开工具路径、生成文件、CubeMX 配置和战队同步范围（仅影响文本输出）")
	command.Flags().BoolVar(&strict, "strict", false, "存在工程错误或构建必需工具不可用时返回非零退出码")
	command.Flags().BoolVar(&envOnly, "env-only", false, "只检查本机开发环境")
	command.Flags().BoolVar(&projectOnly, "project-only", false, "只检查工程，找不到工程时报告错误")
	command.Flags().BoolVar(&all, "all-targets", false, "核对所有构建目标的 YAML 配置与代码（通常只核对默认目标或 --target 指定的目标）")
	return command
}

package commands

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/bench"
	"egaforge/studio/internal/cli/utils"
)

// newBenchReportCommand 用 experiment.json 重新渲染实验级报告，不需要串口。
func newBenchReportCommand(settings *utils.Options) *cobra.Command {
	var out string
	command := &cobra.Command{
		Use:   "report <实验目录>",
		Short: "按 experiment.json 重新渲染实验报告",
		Long: "重新渲染 ega bench run 产生的实验报告，不需要连接硬件；" +
			"改了渲染或判据之后可以拿已有采集重跑。",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_ = settings
			dir, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			experiment, err := bench.LoadExperiment(dir)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("%s 下没有 %s：只有 ega bench run 产生的实验目录才有实验级报告",
						dir, bench.ExperimentName)
				}
				return err
			}
			if out != "" {
				dir, err = filepath.Abs(out)
				if err != nil {
					return err
				}
			}
			if err := bench.WriteExperimentReport(dir, experiment); err != nil {
				return err
			}
			fmt.Printf("实验报告 %s\n", filepath.Join(dir, "report.html"))
			return nil
		},
	}
	command.Flags().StringVar(&out, "out", "", "输出目录；默认写回实验目录")
	return command
}

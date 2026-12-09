package cli

import (
	"fmt"
	"os/exec"

	"github.com/spf13/cobra"
)

// doctorTools 是固件构建与烧录所需的工具链。
// 与 TypeScript 版的差异：不再检查 node（工具本身已不依赖 Node.js）。
var doctorTools = []string{"cmake", "ninja", "openocd", "arm-none-eabi-gcc"}

func newDoctorCommand(settings *globalOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "检查项目工具链依赖是否可用",
		RunE: func(_ *cobra.Command, _ []string) error {
			root, err := projectRoot(settings)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(doctorTools))
			allAvailable := true
			for _, name := range doctorTools {
				_, lookErr := exec.LookPath(name)
				status := "可用"
				if lookErr != nil {
					status = "缺失"
					allAvailable = false
				}
				rows = append(rows, []string{name, status})
			}
			result := "OK"
			if !allAvailable {
				result = "WARN"
			}
			fmt.Println(formatStatus(result, "工具链依赖检查"))
			fmt.Println("项目：" + root)
			fmt.Println(formatTable([]string{"命令", "状态"}, rows))
			return nil
		},
	}
}

package commands

import (
	"fmt"

	"github.com/spf13/cobra"
)

// NewVersionCommand 创建显示构建版本的命令。
func NewVersionCommand(version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "显示工具版本",
		RunE: func(_ *cobra.Command, _ []string) error {
			fmt.Printf("EGA Forge Host CLI %s\n", version)
			return nil
		},
	}
}

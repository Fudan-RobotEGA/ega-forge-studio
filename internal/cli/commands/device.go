package commands

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/transport"
)

// NewDeviceCommand 创建设备发现命令组。
func NewDeviceCommand(settings *utils.Options) *cobra.Command {
	device := &cobra.Command{
		Use:   "device",
		Short: "发现串口并检查 Debug 通信",
	}
	device.AddCommand(&cobra.Command{
		Use:   "ports",
		Short: "列出系统发现的串口及设备信息",
		RunE: func(_ *cobra.Command, _ []string) error {
			ports, err := transport.ListPorts()
			if err != nil {
				return err
			}
			switch settings.Format {
			case "json", "jsonl":
				encoder := json.NewEncoder(os.Stdout)
				if settings.Format == "json" {
					encoder.SetIndent("", "  ")
				}
				return encoder.Encode(ports)
			case "human":
				if len(ports) == 0 {
					fmt.Println("未发现串口设备")
					return nil
				}
				rows := make([][]string, 0, len(ports))
				for _, port := range ports {
					rows = append(rows, []string{port.Path})
				}
				fmt.Println(utils.FormatTable([]string{"端口"}, rows))
				return nil
			default:
				return fmt.Errorf("未知输出格式: %s", settings.Format)
			}
		},
	})
	return device
}

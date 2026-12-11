package commands

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
)

var firmwareDescriptions = map[string]string{
	"build":  "编译指定目标，不连接调试器",
	"flash":  "使用已有构建产物烧录，不重新编译",
	"deploy": "先构建，再通过指定调试器烧录",
}

// NewFirmwareCommand 创建固件构建、烧录与部署命令组。
func NewFirmwareCommand(settings *utils.Options) *cobra.Command {
	firmware := &cobra.Command{
		Use:   "firmware",
		Short: "构建、烧录或构建后烧录指定固件目标",
	}
	for _, action := range []string{"build", "flash", "deploy"} {
		firmware.AddCommand(newFirmwareActionCommand(settings, action))
	}
	return firmware
}

// firmwarePreset 把目标与构建配置映射到 CMake 预设：比赛固件默认使用
// arm-release（-O2 -g3），Bench 固定使用 Debug 的 arm-bench，便于离线单步。
func firmwarePreset(selected string, profile string) (string, error) {
	if selected == "test" {
		if profile != "release" {
			return "", fmt.Errorf("Bench 目标只支持 release 配置（对应 arm-bench 预设）")
		}
		return "arm-bench", nil
	}
	switch profile {
	case "release":
		return "arm-release", nil
	case "debug":
		return "arm-debug", nil
	default:
		return "", fmt.Errorf("未知构建配置 %q：可选 release 或 debug", profile)
	}
}

func newFirmwareActionCommand(settings *utils.Options, action string) *cobra.Command {
	var probe string
	var adapterSpeed int
	var profile string
	var firmwareFile string
	command := &cobra.Command{
		Use:   action + " [target]",
		Short: firmwareDescriptions[action],
		RunE: func(_ *cobra.Command, args []string) error {
			selected := targetFrom(settings, args)
			explicitFile := strings.TrimSpace(firmwareFile)
			standaloneFlash := action == "flash" && explicitFile != ""

			var preset, root, binaryDir string
			var err error
			if standaloneFlash {
				root, err = utils.ProjectRoot(settings)
				if err != nil {
					if (settings != nil && strings.TrimSpace(settings.Root) != "") || strings.TrimSpace(os.Getenv("EGA_ROOT")) != "" {
						return err
					}
					root = os.TempDir()
				}
			} else {
				preset, err = firmwarePreset(selected, profile)
				if err != nil {
					return err
				}
				root, err = utils.ProjectRoot(settings)
				if err != nil {
					return err
				}
				binaryDir, err = resolveCMakePresetBinaryDir(root, preset)
				if err != nil {
					return err
				}
			}

			requiredCategories := make([]utils.ToolCategory, 0, 2)
			if action != "flash" {
				requiredCategories = append(requiredCategories, utils.ToolCategoryBuild)
			}
			if action != "build" {
				requiredCategories = append(requiredCategories, utils.ToolCategoryFlash)
			}
			if err := utils.RequireTools(requiredCategories...); err != nil {
				return err
			}

			if action != "flash" {
				fmt.Println(utils.FormatStatus("INFO", "开始构建目标 "+selected+"（"+preset+"）"))
				if err := utils.RunProcess("cmake", []string{"--preset", preset, root}, root); err != nil {
					return err
				}
				if err := utils.RunProcess("cmake", []string{"--build", "--preset", preset}, root); err != nil {
					return err
				}
				fmt.Println(utils.FormatStatus("OK", "目标 "+selected+" 构建完成"))
			}

			if action != "build" {
				artifact, err := resolveFirmwareArtifact(binaryDir, explicitFile)
				if err != nil {
					return err
				}
				arguments := []string{"-f", "interface/cmsis-dap.cfg", "-c", "transport select swd"}
				if probe == "stlink" {
					arguments = []string{"-f", "interface/stlink.cfg", "-c", "transport select hla_swd"}
				}
				arguments = append(arguments,
					"-f", "target/stm32h7x.cfg",
					"-c", fmt.Sprintf("adapter speed %d", adapterSpeed),
					"-c", utils.FormatOpenOCDProgramCommand(artifact),
				)
				fmt.Println(utils.FormatStatus("INFO", "开始烧录 "+artifact+"（"+probe+"）"))
				if err := utils.RunProcess("openocd", arguments, root); err != nil {
					return err
				}
				label := "目标 " + selected
				if standaloneFlash {
					label = artifact
				}
				fmt.Println(utils.FormatStatus("OK", label+" 烧录完成"))
			}
			return nil
		},
	}
	command.Flags().StringVar(&probe, "probe", "cmsis-dap", "调试器类型：stlink 或 cmsis-dap")
	command.Flags().IntVar(&adapterSpeed, "adapter-speed", 10000, "SWD 时钟频率，单位 kHz")
	command.Flags().StringVar(&profile, "profile", "release",
		"构建配置：release（-O2 -g3，比赛与采集默认）或 debug（-O0 -g3，可单步）")
	if action != "build" {
		command.Flags().StringVar(&firmwareFile, "file", "", "指定要烧录的固件文件路径；未指定时默认使用构建目录中的 bin/EGAForge")
	}
	return command
}

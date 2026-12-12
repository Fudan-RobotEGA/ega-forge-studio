package commands

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/update"
)

// NewStudioCommand 只负责启动桌面端，工程定位和加载失败时的诊断交给 Studio。
func NewStudioCommand(settings *utils.Options) *cobra.Command {
	var demo bool
	command := &cobra.Command{
		Use:   "studio",
		Short: "启动 EGA-Studio 桌面端",
		Long: "以当前目录为工作目录启动 EGA-Studio 桌面端，启动后立即返回终端。\n" +
			"默认由 Studio 向上查找工程，也可通过 --root 指定工程根目录。",
		Example: "  ega studio\n  ega studio --demo\n  ega studio --root ./Hero",
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			asset, supported := update.SelfUpdateStudioAsset(runtime.GOOS, runtime.GOARCH)
			if !supported {
				return fmt.Errorf("当前平台 %s/%s 暂不提供 EGA-Studio，请在 Windows amd64 上启动", runtime.GOOS, runtime.GOARCH)
			}
			cli, err := os.Executable()
			if err != nil {
				return fmt.Errorf("无法定位 EGA-CLI：%w", err)
			}
			path, err := findStudio(filepath.Dir(cli), asset)
			if err != nil {
				return err
			}
			child, err := studioProcess(path, settings, demo)
			if err != nil {
				return err
			}
			if err := child.Start(); err != nil {
				return fmt.Errorf("启动 EGA-Studio 失败（%s）：%w", path, err)
			}
			return child.Process.Release()
		},
	}
	command.Flags().BoolVar(&demo, "demo", false, "启动 Studio 时启用演示数据")
	return command
}

// 优先使用与 CLI 一同解压或构建的程序，再查找安装版。避免从当前工程目录搜索程序。
func findStudio(cliDir, asset string) (string, error) {
	for _, name := range []string{asset, "ega-studio.exe"} {
		path := filepath.Join(cliDir, name)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	home, err := update.EGAHomeDir()
	if err != nil {
		return "", err
	}
	path, err := filepath.Abs(filepath.Join(home, "studio", "ega-studio.exe"))
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("未找到 EGA-Studio，请运行 ega update --studio 安装")
	}
	return path, nil
}

func studioProcess(path string, settings *utils.Options, demo bool) (*exec.Cmd, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("无法获取当前工作目录：%w", err)
	}
	cmd := exec.Command(path)
	cmd.Dir = cwd
	if settings.Root != "" {
		cmd.Args = append(cmd.Args, "--root", settings.Root)
	}
	if demo {
		cmd.Args = append(cmd.Args, "--demo")
	}
	if settings.SkipUpdateCheck {
		cmd.Env = append(os.Environ(), "EGA_NO_UPDATE_CHECK=1")
	}
	configureDetachedGUIProcess(cmd)
	return cmd, nil
}

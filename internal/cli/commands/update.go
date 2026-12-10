package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
)

// NewUpdateCommand 创建自我更新命令，用于更新 ega CLI 与 EGA Studio 桌面端。
func NewUpdateCommand(currentVersion string) *cobra.Command {
	var checkOnly bool
	var cliOnly bool
	var withStudio bool
	var force bool

	command := &cobra.Command{
		Use:   "update [version]",
		Short: "更新 ega CLI 与 EGA Studio 到最新或指定版本",
		Args:  cobra.MaximumNArgs(1),
		Example: strings.Join([]string{
			"  ega update",
			"  ega update --check",
			"  ega update v0.4.3",
			"  ega update --cli-only",
			"  ega update --studio",
		}, "\n"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cliOnly && withStudio {
				return fmt.Errorf("--cli-only 和 --studio 不能同时使用")
			}
			requested := ""
			if len(args) > 0 {
				requested = args[0]
			}
			return runSelfUpdate(cmd, selfUpdateRequest{
				CurrentVersion: currentVersion,
				Requested:      requested,
				CheckOnly:      checkOnly,
				CLIOnly:        cliOnly,
				WithStudio:     withStudio,
				Force:          force,
			})
		},
	}

	command.Flags().BoolVar(&checkOnly, "check", false, "仅检查是否有新版本，不下载安装")
	command.Flags().BoolVar(&cliOnly, "cli-only", false, "仅更新 CLI，跳过 EGA Studio 桌面端")
	command.Flags().BoolVar(&withStudio, "studio", false, "同时安装或更新 EGA Studio 桌面端（Windows）")
	command.Flags().BoolVar(&force, "force", false, "即使已是目标版本也强制重新安装")
	return command
}

type selfUpdateRequest struct {
	CurrentVersion string
	Requested      string
	CheckOnly      bool
	CLIOnly        bool
	WithStudio     bool
	Force          bool
}

func runSelfUpdate(cmd *cobra.Command, req selfUpdateRequest) error {
	out := cmd.OutOrStdout()
	cliAsset, supported := utils.SelfUpdateCLIAsset(runtime.GOOS, runtime.GOARCH)
	if !supported {
		return fmt.Errorf("当前平台 %s/%s 暂不提供预编译 Release 资产，请从源码构建", runtime.GOOS, runtime.GOARCH)
	}

	tag, err := utils.ResolveSelfUpdateTag(req.Requested)
	if err != nil {
		return err
	}
	targetVersion := strings.TrimPrefix(tag, "v")
	cmp, comparable := utils.CompareSemver(req.CurrentVersion, targetVersion)

	if req.CheckOnly {
		_, _ = fmt.Fprintf(out, "当前版本：%s (%s/%s)\n", req.CurrentVersion, runtime.GOOS, runtime.GOARCH)
		_, _ = fmt.Fprintf(out, "目标版本：%s\n", tag)
		if comparable && cmp >= 0 {
			_, _ = fmt.Fprintln(out, "当前已是最新版本。")
		} else {
			_, _ = fmt.Fprintf(out, "发现新版本 %s，运行 ega update 即可更新。\n", tag)
		}
		return nil
	}

	if !req.Force && req.Requested == "" && comparable && cmp >= 0 {
		_, _ = fmt.Fprintf(out, "当前版本 %s 已是最新（最新 Release：%s）；如需强制重装请加 --force。\n", req.CurrentVersion, tag)
		return nil
	}

	egaHome, err := utils.EGAHomeDir()
	if err != nil {
		return err
	}
	cliTarget, err := utils.ResolveCLITargetPath()
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "正在获取 %s 的校验清单...\n", tag)
	checksums, err := utils.FetchReleaseChecksums(tag)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "正在下载并更新 CLI（%s）...\n", cliAsset)
	if err := utils.DownloadAndInstallSelfUpdate(utils.SelfUpdateAssetOptions{
		Tag:          tag,
		AssetName:    cliAsset,
		ExpectedHash: checksums[cliAsset],
		TargetPath:   cliTarget,
		CacheDir:     filepath.Join(egaHome, "cli", "cache"),
		GOOS:         runtime.GOOS,
		SmokeVersion: true,
	}); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "已更新 CLI 到 %s（%s）\n", tag, cliTarget)

	studioAsset, studioSupported := utils.SelfUpdateStudioAsset(runtime.GOOS, runtime.GOARCH)
	if !req.CLIOnly && studioSupported {
		studioTarget := filepath.Join(egaHome, "studio", "ega-studio.exe")
		_, statErr := os.Stat(studioTarget)
		shouldUpdateStudio := req.WithStudio || statErr == nil
		if shouldUpdateStudio {
			_, _ = fmt.Fprintf(out, "正在下载并更新 EGA Studio（%s）...\n", studioAsset)
			if err := utils.DownloadAndInstallSelfUpdate(utils.SelfUpdateAssetOptions{
				Tag:          tag,
				AssetName:    studioAsset,
				ExpectedHash: checksums[studioAsset],
				TargetPath:   studioTarget,
				CacheDir:     filepath.Join(egaHome, "studio", "cache"),
				GOOS:         runtime.GOOS,
				SmokeVersion: false,
			}); err != nil {
				return fmt.Errorf("更新 EGA Studio 失败（请先关闭正在运行的 EGA Studio 后重试）：%w", err)
			}
			_, _ = fmt.Fprintf(out, "已更新 EGA Studio 到 %s（%s）\n", tag, studioTarget)
		}
	} else if req.WithStudio && !studioSupported {
		_, _ = fmt.Fprintf(out, "当前平台 %s/%s 暂不提供 EGA Studio 桌面端预编译资产，已跳过桌面端更新。\n", runtime.GOOS, runtime.GOARCH)
	}

	return nil
}

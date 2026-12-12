package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/update"
)

// NewUpdateCommand 创建自我更新命令，用于更新 ega CLI 与 EGA Studio 桌面端。
func NewUpdateCommand(currentVersion string) *cobra.Command {
	var checkOnly bool
	var cliOnly bool
	var withStudio bool
	var force bool

	command := &cobra.Command{
		Use:   "update [version]",
		Short: "更新 EGA-CLI 与 EGA-Studio 到最新或指定版本",
		Args:  cobra.MaximumNArgs(1),
		Example: strings.Join([]string{
			"  ega update",
			"  ega update --check",
			"  ega update v0.5.0",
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
	command.Flags().BoolVar(&cliOnly, "cli-only", false, "仅更新 EGA-CLI，跳过 EGA-Studio 桌面端")
	command.Flags().BoolVar(&withStudio, "studio", false, "同时安装或更新 EGA-Studio 桌面端（Windows）")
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

type selfUpdateDependencies struct {
	goos, goarch   string
	resolveTag     func(string) (string, error)
	homeDir        func() (string, error)
	cliTarget      func() (string, error)
	fetchChecksums func(string) (map[string]string, error)
	install        func(update.SelfUpdateAssetOptions) error
}

func runSelfUpdate(cmd *cobra.Command, req selfUpdateRequest) error {
	return runSelfUpdateWithDependencies(cmd, req, selfUpdateDependencies{
		goos: runtime.GOOS, goarch: runtime.GOARCH,
		resolveTag: update.ResolveSelfUpdateTag, homeDir: update.EGAHomeDir,
		cliTarget: update.ResolveCLITargetPath, fetchChecksums: update.FetchReleaseChecksums,
		install: update.DownloadAndInstallSelfUpdate,
	})
}

func runSelfUpdateWithDependencies(cmd *cobra.Command, req selfUpdateRequest, deps selfUpdateDependencies) error {
	out := cmd.OutOrStdout()
	cliAsset, supported := update.SelfUpdateCLIAsset(deps.goos, deps.goarch)
	if !supported {
		return fmt.Errorf("当前平台 %s/%s 暂不提供预编译 Release 资产，请从源码构建", deps.goos, deps.goarch)
	}

	tag, err := deps.resolveTag(req.Requested)
	if err != nil {
		return err
	}
	targetVersion := strings.TrimPrefix(tag, "v")
	cmp, comparable := update.CompareSemver(req.CurrentVersion, targetVersion)

	updateCLI := req.Force || req.Requested != "" || !comparable || cmp < 0
	egaHome, err := deps.homeDir()
	if err != nil {
		return err
	}
	if strings.TrimSpace(req.Requested) == "" {
		update.Record(egaHome, "", tag)
	}
	studioAsset, studioSupported := update.SelfUpdateStudioAsset(deps.goos, deps.goarch)
	studioTarget := filepath.Join(egaHome, "studio", "ega-studio.exe")
	studioVersionPath := filepath.Join(egaHome, "studio", "VERSION")
	updateStudio := false
	if !req.CLIOnly && studioSupported {
		_, statErr := os.Stat(studioTarget)
		if statErr != nil && !os.IsNotExist(statErr) {
			return fmt.Errorf("检查 EGA-Studio 安装失败：%w", statErr)
		}
		if req.WithStudio || statErr == nil {
			// Studio 与 CLI 共用 Release 标签；仅在成功安装后记录该标签。
			// 旧安装缺少记录时补装一次，部分更新失败时保留旧记录以便重试。
			installedTag, readErr := os.ReadFile(studioVersionPath)
			if readErr != nil && !os.IsNotExist(readErr) {
				return fmt.Errorf("读取 EGA-Studio 安装版本失败：%w", readErr)
			}
			studioCmp, studioComparable := update.CompareSemver(string(installedTag), targetVersion)
			updateStudio = req.WithStudio || req.Force || req.Requested != "" || !studioComparable || studioCmp < 0
		}
	} else if req.WithStudio && !studioSupported {
		_, _ = fmt.Fprintf(out, "当前平台 %s/%s 暂不提供 EGA-Studio 桌面端预编译资产，已跳过桌面端更新。\n", deps.goos, deps.goarch)
	}

	if req.CheckOnly {
		_, _ = fmt.Fprintf(out, "当前版本：%s (%s/%s)\n", req.CurrentVersion, deps.goos, deps.goarch)
		_, _ = fmt.Fprintf(out, "目标版本：%s\n", tag)
		if updateCLI || updateStudio {
			_, _ = fmt.Fprintf(out, "有组件需要安装或更新到 %s。\n", tag)
		} else {
			_, _ = fmt.Fprintln(out, "当前已是最新版本。")
		}
		return nil
	}
	if !updateCLI && !updateStudio {
		_, _ = fmt.Fprintf(out, "当前版本 %s 已是最新（最新 Release：%s）；如需强制重装请加 --force。\n", req.CurrentVersion, tag)
		return nil
	}

	_, _ = fmt.Fprintf(out, "正在获取 %s 的校验清单...\n", tag)
	checksums, err := deps.fetchChecksums(tag)
	if err != nil {
		return err
	}

	if updateCLI {
		cliTarget, err := deps.cliTarget()
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(out, "正在下载并更新 EGA-CLI（%s）...\n", cliAsset)
		if err := deps.install(update.SelfUpdateAssetOptions{
			Tag: tag, AssetName: cliAsset, ExpectedHash: checksums[cliAsset],
			TargetPath: cliTarget, CacheDir: filepath.Join(egaHome, "cli", "cache"),
			GOOS: deps.goos, SmokeVersion: true,
		}); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(out, "已更新 EGA-CLI 到 %s（%s）\n", tag, cliTarget)
	}

	if updateStudio {
		_, _ = fmt.Fprintf(out, "正在下载并更新 EGA-Studio（%s）...\n", studioAsset)
		if err := deps.install(update.SelfUpdateAssetOptions{
			Tag: tag, AssetName: studioAsset, ExpectedHash: checksums[studioAsset],
			TargetPath: studioTarget, CacheDir: filepath.Join(egaHome, "studio", "cache"),
			GOOS: deps.goos,
		}); err != nil {
			return fmt.Errorf("更新 EGA-Studio 失败（请先关闭正在运行的 EGA-Studio 后重试）：%w", err)
		}
		if err := os.WriteFile(studioVersionPath, []byte(tag+"\n"), 0o644); err != nil {
			return fmt.Errorf("记录 EGA-Studio 安装版本失败，请重新运行 ega update：%w", err)
		}
		_, _ = fmt.Fprintf(out, "已更新 EGA-Studio 到 %s（%s）\n", tag, studioTarget)
	}

	return nil
}

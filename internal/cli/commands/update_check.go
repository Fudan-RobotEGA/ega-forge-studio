package commands

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/update"
)

const backgroundUpdateCheckCmdName = "__check-update"

type UpdateCheckOptions struct {
	CLIVersion  string
	ProjectRoot string
	HomeDir     string
	Stderr      io.Writer
	Now         func() time.Time
	Spawn       func(args []string) error
}

// NotifyAndRefreshUpdates 只读取已有缓存，过期后由后台进程刷新。
func NotifyAndRefreshUpdates(opts UpdateCheckOptions) {
	file, err := update.CacheFile(opts.HomeDir)
	if err != nil {
		return
	}
	now := time.Now()
	if opts.Now != nil {
		now = opts.Now()
	}
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	s := update.Read(file)
	var notices []string
	checkCLI := strings.TrimSpace(opts.CLIVersion) != "" && !strings.Contains(opts.CLIVersion, "-dev")
	if cmp, ok := update.CompareSemver(opts.CLIVersion, s.CLI.Latest); checkCLI && ok && cmp < 0 {
		notices = append(notices, fmt.Sprintf("[提示] EGA-CLI 有新版本 %s（当前 %s），可运行 ega update 更新。", s.CLI.Latest, opts.CLIVersion))
	}
	var url string
	if strings.TrimSpace(opts.ProjectRoot) != "" {
		if m, err := config.LoadManifest(opts.ProjectRoot); err == nil && m.Project.Type != config.ProjectTypeForge {
			url = m.UpstreamURL()
			latest := s.Forge[url].Latest
			if cmp, ok := update.CompareSemver(m.Forge.Version, latest); ok && cmp < 0 {
				notices = append(notices, fmt.Sprintf("[提示] EGA-Forge 有新版本 %s（当前 %s），可运行 ega sync 更新（建议先提交或备份本地代码）。", latest, m.Forge.Version))
			}
		}
	}
	if len(notices) > 0 {
		fmt.Fprintln(stderr)
		for _, line := range notices {
			fmt.Fprintln(stderr, line)
		}
	}
	needCLI := checkCLI && s.CLI.NeedsRefresh(now)
	needForge := url != "" && s.Forge[url].NeedsRefresh(now)
	if !needCLI && !needForge {
		return
	}
	if s.SpawnedAt > 0 && now.Sub(time.UnixMilli(s.SpawnedAt)) < time.Minute {
		return
	}
	s.SpawnedAt = now.UnixMilli()
	update.Write(file, s)
	args := []string{backgroundUpdateCheckCmdName}
	if needCLI {
		args = append(args, "--cli")
	}
	if needForge {
		args = append(args, "--forge-upstream", url, "--forge-root", opts.ProjectRoot)
	}
	spawn := opts.Spawn
	if spawn == nil {
		spawn = spawnDetachedUpdateCheck
	}
	_ = spawn(args)
}

func spawnDetachedUpdateCheck(args []string) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(executable, args...)
	cmd.Env = append(os.Environ(), "EGA_NO_UPDATE_CHECK=1")
	configureDetachedProcess(cmd)
	return cmd.Start()
}

// NewBackgroundUpdateCheckCommand 创建隐藏子命令，用于在脱离进程中静默刷新版本缓存。
func NewBackgroundUpdateCheckCommand() *cobra.Command {
	var req update.Request
	command := &cobra.Command{Use: backgroundUpdateCheckCmdName, Short: "内部后台版本检查命令", Hidden: true, Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			update.Check(req)
			return nil
		}}
	command.Flags().BoolVar(&req.CheckCLI, "cli", false, "检查 EGA-CLI 最新版本")
	command.Flags().StringVar(&req.ForgeUpstream, "forge-upstream", "", "待检查的 EGA-Forge 上游仓库地址")
	command.Flags().StringVar(&req.ForgeRoot, "forge-root", "", "用于执行检查的工程根目录")
	return command
}

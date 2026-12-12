package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
)

const (
	// updateCheckInterval 是版本检查成功后的缓存有效期。
	updateCheckInterval = 24 * time.Hour
	// updateCheckFailureInterval 是检查失败（断网/超时）后的退避冷却时间。
	updateCheckFailureInterval = 6 * time.Hour
	// updateCheckSpawnCooldown 防止短时间连续调用 CLI 时拉起多个后台检查进程。
	updateCheckSpawnCooldown = 1 * time.Minute
	// updateCheckTimeout 是后台脱离进程访问远端的单次超时上限。
	updateCheckTimeout = 4 * time.Second
	// backgroundUpdateCheckCmdName 是内部隐藏子命令名，供脱离后台进程刷新版本缓存。
	backgroundUpdateCheckCmdName = "__check-update"
)

type updateCheckEntry struct {
	CheckedAt int64  `json:"checkedAt"`
	Latest    string `json:"latest,omitempty"`
	// Failed 表示上次检查未成功（离线、超时或远端异常），进入短冷却周期。
	Failed bool `json:"failed,omitempty"`
}

type updateCheckState struct {
	CLI       updateCheckEntry            `json:"cli,omitempty"`
	Forge     map[string]updateCheckEntry `json:"forge,omitempty"`
	SpawnedAt int64                       `json:"spawnedAt,omitempty"`
}

// UpdateCheckOptions 控制命令结束后的零阻塞版本提示与后台刷新。
type UpdateCheckOptions struct {
	CLIVersion  string
	ProjectRoot string
	HomeDir     string
	Stderr      io.Writer
	Now         func() time.Time
	Spawn       func(args []string) error
}

func updateCheckCacheFile(homeDir string) (string, error) {
	if strings.TrimSpace(homeDir) == "" {
		var err error
		homeDir, err = utils.EGAHomeDir()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(homeDir, "update-check.json"), nil
}

func readUpdateCheckState(file string) updateCheckState {
	data, err := os.ReadFile(file)
	if err != nil {
		return updateCheckState{}
	}
	var state updateCheckState
	if err := json.Unmarshal(data, &state); err != nil {
		return updateCheckState{}
	}
	return state
}

func writeUpdateCheckState(file string, state updateCheckState) {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return
	}
	data = append(data, '\n')
	dir := filepath.Dir(file)
	if os.MkdirAll(dir, 0o755) != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "update-check-*.tmp")
	if err != nil {
		_ = os.WriteFile(file, data, 0o644)
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	if err := os.Rename(tmpPath, file); err != nil {
		_ = os.WriteFile(file, data, 0o644)
		_ = os.Remove(tmpPath)
	}
}

func (e updateCheckEntry) needsRefresh(now time.Time) bool {
	if e.CheckedAt <= 0 {
		return true
	}
	interval := updateCheckInterval
	if e.Failed {
		interval = updateCheckFailureInterval
	}
	return now.Sub(time.UnixMilli(e.CheckedAt)) >= interval
}

func isDevCLIVersion(version string) bool {
	trimmed := strings.TrimSpace(version)
	return trimmed == "" || strings.Contains(trimmed, "-dev")
}

// NotifyAndRefreshUpdates 在命令结束后只读本地缓存并输出更新提示（0ms 网络阻塞）；
// 若缓存过期，则拉起脱离终端的后台子进程异步刷新，主进程立即返回。
func NotifyAndRefreshUpdates(opts UpdateCheckOptions) {
	cacheFile, err := updateCheckCacheFile(opts.HomeDir)
	if err != nil {
		return
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}

	state := readUpdateCheckState(cacheFile)

	var notices []string
	checkCLI := !isDevCLIVersion(opts.CLIVersion)
	if checkCLI && state.CLI.Latest != "" {
		if cmp, ok := utils.CompareSemver(opts.CLIVersion, state.CLI.Latest); ok && cmp < 0 {
			notices = append(notices, fmt.Sprintf("[提示] EGA-CLI 有新版本 %s（当前 %s），可运行 ega update 更新。", state.CLI.Latest, opts.CLIVersion))
		}
	}

	var forgeUpstream string
	if strings.TrimSpace(opts.ProjectRoot) != "" {
		if manifest, err := config.LoadManifest(opts.ProjectRoot); err == nil && manifest.Project.Type != config.ProjectTypeForge {
			forgeUpstream = manifest.UpstreamURL()
			if entry, ok := state.Forge[forgeUpstream]; ok && entry.Latest != "" {
				current, currentOK := parseVersionTag(manifest.Forge.Version)
				available, availableOK := parseVersionTag(entry.Latest)
				if currentOK && availableOK && compareVersionTags(available, current) > 0 {
					notices = append(notices, fmt.Sprintf("[提示] EGA-Forge 有新版本 %s（当前 %s），可运行 ega sync 更新（建议先提交或备份本地代码）。", entry.Latest, manifest.Forge.Version))
				}
			}
		}
	}

	if len(notices) > 0 {
		_, _ = fmt.Fprintln(stderr)
		for _, line := range notices {
			_, _ = fmt.Fprintln(stderr, line)
		}
	}

	needCLI := checkCLI && state.CLI.needsRefresh(now)
	needForge := forgeUpstream != "" && state.Forge[forgeUpstream].needsRefresh(now)
	if !needCLI && !needForge {
		return
	}
	if state.SpawnedAt > 0 && now.Sub(time.UnixMilli(state.SpawnedAt)) < updateCheckSpawnCooldown {
		return
	}

	state.SpawnedAt = now.UnixMilli()
	writeUpdateCheckState(cacheFile, state)

	args := []string{backgroundUpdateCheckCmdName}
	if needCLI {
		args = append(args, "--cli")
	}
	if needForge {
		args = append(args, "--forge-upstream", forgeUpstream, "--forge-root", opts.ProjectRoot)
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
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.Env = append(os.Environ(), "EGA_NO_UPDATE_CHECK=1")
	configureDetachedProcess(cmd)
	return cmd.Start()
}

// NewBackgroundUpdateCheckCommand 创建隐藏子命令，用于在脱离进程中静默刷新版本缓存。
func NewBackgroundUpdateCheckCommand() *cobra.Command {
	var checkCLI bool
	var forgeUpstream string
	var forgeRoot string

	command := &cobra.Command{
		Use:    backgroundUpdateCheckCmdName,
		Short:  "内部后台版本检查命令",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			runBackgroundUpdateCheck(backgroundCheckRequest{
				CheckCLI:      checkCLI,
				ForgeUpstream: strings.TrimSpace(forgeUpstream),
				ForgeRoot:     strings.TrimSpace(forgeRoot),
				ResolveCLI:    utils.ResolveSelfUpdateTagWithin,
				ResolveForge:  latestStableTagWithin,
			})
			return nil
		},
	}
	command.Flags().BoolVar(&checkCLI, "cli", false, "检查 EGA-CLI 最新版本")
	command.Flags().StringVar(&forgeUpstream, "forge-upstream", "", "待检查的 EGA-Forge 上游仓库地址")
	command.Flags().StringVar(&forgeRoot, "forge-root", "", "用于执行检查的工程根目录")
	return command
}

type backgroundCheckRequest struct {
	HomeDir       string
	CheckCLI      bool
	ForgeUpstream string
	ForgeRoot     string
	Now           func() time.Time
	ResolveCLI    func(time.Duration) (string, error)
	ResolveForge  func(root, url string, timeout time.Duration) (string, error)
}

func runBackgroundUpdateCheck(req backgroundCheckRequest) {
	if !req.CheckCLI && req.ForgeUpstream == "" {
		return
	}
	cacheFile, err := updateCheckCacheFile(req.HomeDir)
	if err != nil {
		return
	}
	nowFn := req.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	var cliEntry *updateCheckEntry
	if req.CheckCLI && req.ResolveCLI != nil {
		latest, checkErr := req.ResolveCLI(updateCheckTimeout)
		checkedAt := nowFn().UnixMilli()
		if checkErr != nil || strings.TrimSpace(latest) == "" {
			cliEntry = &updateCheckEntry{CheckedAt: checkedAt, Failed: true}
		} else {
			cliEntry = &updateCheckEntry{CheckedAt: checkedAt, Latest: strings.TrimSpace(latest)}
		}
	}

	var forgeEntry *updateCheckEntry
	if req.ForgeUpstream != "" && req.ResolveForge != nil {
		root := req.ForgeRoot
		if root == "" {
			root = "."
		}
		latest, checkErr := req.ResolveForge(root, req.ForgeUpstream, updateCheckTimeout)
		checkedAt := nowFn().UnixMilli()
		if checkErr != nil || strings.TrimSpace(latest) == "" {
			forgeEntry = &updateCheckEntry{CheckedAt: checkedAt, Failed: true}
		} else {
			forgeEntry = &updateCheckEntry{CheckedAt: checkedAt, Latest: strings.TrimSpace(latest)}
		}
	}

	// 写回前重新读取一次缓存，保留期间其他进程写入的记录。
	state := readUpdateCheckState(cacheFile)
	if cliEntry != nil {
		state.CLI = *cliEntry
	}
	if forgeEntry != nil {
		if state.Forge == nil {
			state.Forge = make(map[string]updateCheckEntry)
		}
		state.Forge[req.ForgeUpstream] = *forgeEntry
	}
	writeUpdateCheckState(cacheFile, state)
}

// RecordCLILatestVersion 在 ega update 查到或安装最新版本后顺手刷新本地缓存。
func RecordCLILatestVersion(homeDir, tag string) {
	trimmed := strings.TrimSpace(tag)
	if trimmed == "" {
		return
	}
	cacheFile, err := updateCheckCacheFile(homeDir)
	if err != nil {
		return
	}
	state := readUpdateCheckState(cacheFile)
	state.CLI = updateCheckEntry{
		CheckedAt: time.Now().UnixMilli(),
		Latest:    trimmed,
	}
	writeUpdateCheckState(cacheFile, state)
}

// RecordForgeLatestVersion 在 ega sync 查到或同步最新版本后顺手刷新本地缓存。
func RecordForgeLatestVersion(homeDir, upstreamURL, tag string) {
	trimmedURL := strings.TrimSpace(upstreamURL)
	trimmedTag := strings.TrimSpace(tag)
	if trimmedURL == "" || trimmedTag == "" {
		return
	}
	cacheFile, err := updateCheckCacheFile(homeDir)
	if err != nil {
		return
	}
	state := readUpdateCheckState(cacheFile)
	if state.Forge == nil {
		state.Forge = make(map[string]updateCheckEntry)
	}
	state.Forge[trimmedURL] = updateCheckEntry{
		CheckedAt: time.Now().UnixMilli(),
		Latest:    trimmedTag,
	}
	writeUpdateCheckState(cacheFile, state)
}

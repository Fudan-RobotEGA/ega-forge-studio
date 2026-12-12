package commands

// sync.go 实现 ega sync：依据 egaproject.toml 中的 [forge] 与 [sync] 声明，
// 使用锚定项目根目录的类 .gitignore 路径规则（支持 dir/、单文件、*、?、**），
// 从上游 EGA-Forge 仓库拉取指定稳定版本并镜像同步受管路径（managed），跳过豁免路径（exclude），
// 同步成功后原地更新 [forge].version；业务目录与项目外部文件绝不触碰。

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/syncrules"
)

const (
	updateGitTimeout = 30 * time.Second
)

// NewSyncCommand 创建基于 egaproject.toml 受管路径的项目同步命令。
func NewSyncCommand(settings *utils.Options) *cobra.Command {
	var yes bool
	var force bool
	command := &cobra.Command{
		Use:   "sync [version]",
		Short: "按 egaproject.toml 同步 EGA-Forge 受管文件到指定或最新稳定版本",
		Args:  cobra.MaximumNArgs(1),
		Example: strings.Join([]string{
			"  ega sync",
			"  ega sync v0.5.0",
			"  ega sync --yes",
			"  ega sync --force",
		}, "\n"),
		RunE: func(_ *cobra.Command, arguments []string) error {
			manifest, err := utils.ProjectManifest(settings)
			if err != nil {
				return err
			}
			if err := utils.RequireTools(utils.ToolCategorySync); err != nil {
				return err
			}
			requested := ""
			if len(arguments) > 0 {
				requested = arguments[0]
			}
			return syncProject(manifest, syncOptions{
				Yes:              yes,
				Force:            force,
				RequestedVersion: requested,
				CLIVersion:       settings.CLIVersion,
			})
		},
	}
	command.Flags().BoolVar(&yes, "yes", false, "跳过确认提示，适用于自动化")
	command.Flags().BoolVar(&force, "force", false, "忽略受管路径的本地未提交修改，强制覆盖同步")
	return command
}

type syncOptions struct {
	Yes              bool
	Force            bool
	RequestedVersion string
	CLIVersion       string
}

// gitOutput 是一次 git 调用的原始结果；非零退出码不是 error，由调用方判断。
type gitOutput struct {
	code   int
	stdout string
	stderr string
}

// gitCapture 在指定目录执行 git 并捕获输出。
func gitCapture(directory string, timeout time.Duration, extraEnvironment []string, arguments ...string) (gitOutput, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, "git", arguments...)
	// git 会派生子进程（ls-remote 走 ssh 时尤其明显），超时只杀掉 git 本身时，
	// 子进程仍握着管道，Run 会一直等到它退出——WaitDelay 才是真正的上限。
	command.WaitDelay = 200 * time.Millisecond
	command.Dir = directory
	command.Env = append(os.Environ(), extraEnvironment...)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	runError := command.Run()
	result := gitOutput{stdout: stdout.String(), stderr: stderr.String()}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return result, fmt.Errorf("命令被终止: git %s", strings.Join(arguments, " "))
	}
	if runError == nil {
		return result, nil
	}
	var exitError *exec.ExitError
	if errors.As(runError, &exitError) {
		result.code = exitError.ExitCode()
		return result, nil
	}
	return result, fmt.Errorf("无法执行 git: %w", runError)
}

func nonInteractiveGitEnv() []string {
	sshCommand := os.Getenv("GIT_SSH_COMMAND")
	if sshCommand != "" {
		sshCommand += " -o BatchMode=yes"
	} else {
		sshCommand = "ssh -o BatchMode=yes"
	}
	return []string{"GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=" + sshCommand}
}

type versionTag struct {
	name                string
	major, minor, patch int
}

var versionTagPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

func parseVersionTag(value string) (versionTag, bool) {
	match := versionTagPattern.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return versionTag{}, false
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	patch, _ := strconv.Atoi(match[3])
	return versionTag{name: strings.TrimSpace(value), major: major, minor: minor, patch: patch}, true
}

func compareVersionTags(left, right versionTag) int {
	if left.major != right.major {
		return left.major - right.major
	}
	if left.minor != right.minor {
		return left.minor - right.minor
	}
	return left.patch - right.patch
}

// listStableTagsWithin 通过 ls-remote 取上游全部稳定标签（按版本升序排列）。
func listStableTagsWithin(root, url string, timeout time.Duration) ([]versionTag, error) {
	result, err := gitCapture(root, timeout, nonInteractiveGitEnv(), "ls-remote", "--tags", "--refs", url)
	if err != nil {
		return nil, err
	}
	if result.code != 0 {
		message := strings.TrimSpace(result.stderr)
		if message == "" {
			message = "无法读取上游仓库的版本标签"
		}
		return nil, errors.New(message)
	}
	tags := make([]versionTag, 0, 8)
	for _, line := range strings.Split(strings.ReplaceAll(result.stdout, "\r\n", "\n"), "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		tag, ok := parseVersionTag(strings.TrimPrefix(fields[1], "refs/tags/"))
		if !ok {
			continue
		}
		tags = append(tags, tag)
	}
	sort.Slice(tags, func(left, right int) bool { return compareVersionTags(tags[left], tags[right]) < 0 })
	return tags, nil
}

// latestStableTagWithin 通过 ls-remote 取上游最高稳定标签；没有稳定标签时返回空串。
func latestStableTagWithin(root, url string, timeout time.Duration) (string, error) {
	tags, err := listStableTagsWithin(root, url, timeout)
	if err != nil || len(tags) == 0 {
		return "", err
	}
	return tags[len(tags)-1].name, nil
}

func stdinIsTTY() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func promptToSync(tag, current string, managedCount int) (bool, error) {
	if !stdinIsTTY() || !utils.StdoutIsTTY() {
		return false, errors.New("非交互终端请使用 `ega sync --yes` 确认同步。")
	}
	fmt.Printf("将按 %d 条受管规则把项目从 %s 同步到 %s。继续？[y/N] ", managedCount, current, tag)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return false, nil
	}
	answer := strings.TrimSpace(line)
	return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"), nil
}

// syncProject 执行基于 egaproject.toml 的受管路径同步；所有路径解析严格限定在 manifest.Root 内。
func syncProject(manifest *config.Manifest, opts syncOptions) error {
	if manifest.Project.Type == config.ProjectTypeForge {
		return errors.New("当前项目类型为 forge（模板源仓库本身），禁止执行 ega sync 覆盖自身。")
	}
	if len(manifest.Sync.Managed) == 0 {
		return fmt.Errorf("%s 中的 [sync].managed 为空，没有需要同步的受管路径。", config.ManifestFileName)
	}
	absRoot, err := filepath.Abs(manifest.Root)
	if err != nil {
		return fmt.Errorf("无法解析项目根目录 %q: %w", manifest.Root, err)
	}

	managedRules, err := compileSyncRules(manifest.Sync.Managed)
	if err != nil {
		return fmt.Errorf("%s 中的 [sync].managed 规则无效: %w", config.ManifestFileName, err)
	}
	excludeRules, err := compileSyncRules(manifest.Sync.Exclude)
	if err != nil {
		return fmt.Errorf("%s 中的 [sync].exclude 规则无效: %w", config.ManifestFileName, err)
	}

	if !opts.Force {
		dirty, err := dirtyManagedFiles(absRoot, managedRules, excludeRules)
		if err != nil {
			return err
		}
		if len(dirty) > 0 {
			return fmt.Errorf(
				"受管路径存在未提交的本地修改，已中止同步：\n  %s\n请先提交/还原修改，或使用 --force 强制覆盖，或将自定义路径加入 %s 的 [sync].exclude。",
				strings.Join(dirty, "\n  "),
				config.ManifestFileName,
			)
		}
	}

	url := manifest.UpstreamURL()
	tags, err := listStableTagsWithin(absRoot, url, updateGitTimeout)
	if err != nil {
		return err
	}
	if len(tags) == 0 {
		return fmt.Errorf("上游仓库 %s 没有可用的稳定版本标签。", url)
	}
	if strings.Contains(url, "://") || strings.Contains(url, "@") {
		RecordForgeLatestVersion("", url, tags[len(tags)-1].name)
	}

	targetTag, err := resolveSyncTargetTag(tags, opts.RequestedVersion)
	if err != nil {
		return err
	}

	currentParsed, currentOK := parseVersionTag(manifest.Forge.Version)
	if !opts.Force && currentOK && compareVersionTags(targetTag, currentParsed) <= 0 {
		return fmt.Errorf("当前项目版本 %s 已是目标版本或更新版本（目标 %s）；如需强制重拉请加 --force。", manifest.Forge.Version, targetTag.name)
	}

	stagingDir, err := fetchUpstreamTagToTemp(url, targetTag.name)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	manifestPlan, err := planUpstreamManifestSync(manifest, stagingDir, targetTag.name, opts.CLIVersion)
	if err != nil {
		return err
	}
	effectiveManaged := manifest.Sync.Managed
	if manifestPlan.NextManaged != nil {
		effectiveManaged = manifestPlan.NextManaged
		managedRules, err = compileSyncRules(effectiveManaged)
		if err != nil {
			return fmt.Errorf("合并上游 [sync].managed 规则无效: %w", err)
		}
		if !opts.Force {
			dirty, dirtyErr := dirtyManagedFiles(absRoot, managedRules, excludeRules)
			if dirtyErr != nil {
				return dirtyErr
			}
			if len(dirty) > 0 {
				return fmt.Errorf(
					"新增受管路径存在未提交的本地修改，已中止同步：\n  %s\n请先提交/还原修改，或使用 --force 强制覆盖，或将自定义路径加入 %s 的 [sync].exclude。",
					strings.Join(dirty, "\n  "),
					config.ManifestFileName,
				)
			}
		}
	}

	if manifestPlan.hasChanges() {
		printSyncManifestChanges(targetTag.name, manifest, manifestPlan)
	}

	if !opts.Yes {
		confirmed, err := promptToSync(targetTag.name, manifest.Forge.Version, len(managedRules))
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Println("已取消同步。")
			return nil
		}
	}

	stats, err := applyManagedSync(absRoot, stagingDir, managedRules, excludeRules)
	if err != nil {
		return err
	}

	if err := config.UpdateManifestAfterSync(absRoot, config.ManifestSyncUpdate{
		Version: targetTag.name,
		MinCLI:  manifestPlan.NextMinCLI,
		Managed: manifestPlan.NextManaged,
	}); err != nil {
		return err
	}

	fmt.Println(utils.FormatStatus("OK", fmt.Sprintf(
		"已同步受管路径到 %s（更新 %d 个文件，未变更 %d 个，清理 %d 个旧文件，跳过 %d 个豁免文件）",
		targetTag.name, stats.updated, stats.unchanged, stats.removed, stats.skipped,
	)))
	return nil
}

type upstreamManifestSyncPlan struct {
	NextMinCLI     string
	NextManaged    []string
	AddedManaged   []string
	RemovedManaged []string
}

func (p upstreamManifestSyncPlan) hasChanges() bool {
	return p.NextMinCLI != "" || len(p.AddedManaged) > 0 || len(p.RemovedManaged) > 0
}

func planUpstreamManifestSync(local *config.Manifest, stagingDir, targetTag, cliVersion string) (upstreamManifestSyncPlan, error) {
	var plan upstreamManifestSyncPlan
	if _, err := os.Lstat(config.ManifestPath(stagingDir)); os.IsNotExist(err) {
		return plan, nil
	}
	upVersion, err := config.ReadManifestVersion(stagingDir)
	if err != nil {
		return plan, fmt.Errorf("读取上游版本 %s 的 %s 失败: %w", targetTag, config.ManifestFileName, err)
	}
	if upVersion > config.SupportedManifestVersion || upVersion > local.ManifestVersion {
		return plan, fmt.Errorf(
			"目标版本 %s 需要 manifest_version = %d（当前工程为 %d，当前 CLI 最高支持 %d），存在清单结构变更，请先运行 ega update 升级 CLI 并运行 ega migrate。",
			targetTag, upVersion, local.ManifestVersion, config.SupportedManifestVersion,
		)
	}
	upManifest, err := config.LoadManifest(stagingDir)
	if err != nil {
		return plan, fmt.Errorf("解析上游版本 %s 的 %s 失败: %w", targetTag, config.ManifestFileName, err)
	}
	if strings.TrimSpace(cliVersion) != "" {
		if err := upManifest.CheckMinCLIVersion(cliVersion); err != nil {
			return plan, fmt.Errorf("目标版本 %s 要求更高版本的 EGA-CLI：%w（请先运行 ega update）", targetTag, err)
		}
	}
	if cmp, ok := config.CompareSemVerStrings(upManifest.Forge.MinCLI, local.Forge.MinCLI); ok && cmp > 0 {
		plan.NextMinCLI = upManifest.Forge.MinCLI
	}

	// 计算 [sync].managed 增量：追加上游新增的受管路径，移除上游已废弃且不再存在的受管路径。
	normalizeKey := func(raw string) string {
		trimmed := strings.TrimSpace(raw)
		cleaned := path.Clean(trimmed)
		if strings.HasSuffix(trimmed, "/") {
			return cleaned + "/"
		}
		return cleaned
	}
	upSet := make(map[string]bool, len(upManifest.Sync.Managed))
	for _, item := range upManifest.Sync.Managed {
		upSet[normalizeKey(item)] = true
	}
	localSet := make(map[string]bool, len(local.Sync.Managed))
	next := make([]string, 0, len(local.Sync.Managed)+len(upManifest.Sync.Managed))
	for _, item := range local.Sync.Managed {
		key := normalizeKey(item)
		localSet[key] = true
		if upSet[key] {
			next = append(next, item)
			continue
		}
		// 若该路径在上游清单已移除，且上游目录中确实不存在该路径（非通配符），则视为上游已废弃路径。
		if !strings.ContainsAny(key, "*?[") {
			candidate := filepath.Join(stagingDir, filepath.FromSlash(strings.TrimSuffix(key, "/")))
			if _, statErr := os.Lstat(candidate); os.IsNotExist(statErr) {
				plan.RemovedManaged = append(plan.RemovedManaged, item)
				continue
			}
		}
		next = append(next, item)
	}
	for _, item := range upManifest.Sync.Managed {
		key := normalizeKey(item)
		if !localSet[key] {
			plan.AddedManaged = append(plan.AddedManaged, item)
			next = append(next, item)
		}
	}
	if len(plan.AddedManaged) > 0 || len(plan.RemovedManaged) > 0 {
		plan.NextManaged = next
	}
	return plan, nil
}

func printSyncManifestChanges(targetTag string, local *config.Manifest, plan upstreamManifestSyncPlan) {
	fmt.Printf("目标版本 %s 将同步更新 %s 中的以下字段：\n", targetTag, config.ManifestFileName)
	if plan.NextMinCLI != "" {
		fmt.Printf("  - forge.min_cli：%s → %s\n", local.Forge.MinCLI, plan.NextMinCLI)
	}
	if len(plan.AddedManaged) > 0 {
		fmt.Printf("  - sync.managed 新增：%s\n", strings.Join(plan.AddedManaged, "、"))
	}
	if len(plan.RemovedManaged) > 0 {
		fmt.Printf("  - sync.managed 移除：%s\n", strings.Join(plan.RemovedManaged, "、"))
	}
}

func resolveSyncTargetTag(tags []versionTag, requested string) (versionTag, error) {
	cleaned := strings.TrimPrefix(strings.TrimSpace(requested), "refs/tags/")
	if cleaned == "" {
		return tags[len(tags)-1], nil
	}
	want, ok := parseVersionTag(cleaned)
	if !ok {
		return versionTag{}, fmt.Errorf("版本标签格式无效：%s（应为 vMAJOR.MINOR.PATCH 或 MAJOR.MINOR.PATCH）", cleaned)
	}
	for _, candidate := range tags {
		if candidate.name == cleaned {
			return candidate, nil
		}
	}
	for _, candidate := range tags {
		if compareVersionTags(candidate, want) == 0 {
			return candidate, nil
		}
	}
	return versionTag{}, fmt.Errorf("上游仓库中找不到版本标签 %s", cleaned)
}

func fetchUpstreamTagToTemp(url, tag string) (string, error) {
	tempDir, err := os.MkdirTemp("", "ega-sync-*")
	if err != nil {
		return "", fmt.Errorf("创建同步临时目录失败: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(tempDir)
		}
	}()

	env := nonInteractiveGitEnv()
	if res, err := gitCapture(tempDir, updateGitTimeout, env, "init", "--quiet"); err != nil || res.code != 0 {
		return "", fmt.Errorf("初始化临时同步目录失败: %s", firstNonEmpty(strings.TrimSpace(res.stderr), errString(err)))
	}
	if res, err := gitCapture(tempDir, updateGitTimeout, env, "fetch", "--quiet", "--depth", "1", url, "refs/tags/"+tag); err != nil || res.code != 0 {
		return "", fmt.Errorf("拉取上游版本 %s 失败: %s", tag, firstNonEmpty(strings.TrimSpace(res.stderr), errString(err)))
	}
	if res, err := gitCapture(tempDir, updateGitTimeout, env, "-c", "advice.detachedHead=false", "checkout", "--quiet", "FETCH_HEAD"); err != nil || res.code != 0 {
		return "", fmt.Errorf("检出上游版本 %s 失败: %s", tag, firstNonEmpty(strings.TrimSpace(res.stderr), errString(err)))
	}
	cleanup = false
	return tempDir, nil
}

func compileSyncRules(rawRules []string) ([]syncrules.Rule, error) {
	return syncrules.Compile(rawRules)
}

func matchesSyncRules(repoRel string, rules []syncrules.Rule) bool {
	normalized := normalizeSyncRelPath(repoRel)
	if normalized == "" {
		return false
	}
	for _, rule := range rules {
		if rule.Matches(normalized) {
			return true
		}
	}
	return false
}

// dirtyManagedFiles 返回本地 Git 工作区中位于 managed 内但不在 exclude 中的未提交变更路径。
// 所有路径均严格相对项目根 absRoot 解析（显式传入 --show-toplevel 校验，不依赖 CWD）。
func dirtyManagedFiles(absRoot string, managed, exclude []syncrules.Rule) ([]string, error) {
	check, err := gitCapture(absRoot, updateGitTimeout, nil, "rev-parse", "--show-toplevel")
	if err != nil || check.code != 0 {
		return nil, nil
	}
	topLevel, err := filepath.Abs(strings.TrimSpace(check.stdout))
	if err != nil {
		return nil, nil
	}
	// 当项目根位于某个父级 Git 仓库的子目录中时，需要把 git status 返回的相对路径换算到 absRoot。
	relPrefix := ""
	if !samePath(topLevel, absRoot) {
		rel, relErr := filepath.Rel(topLevel, absRoot)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, nil
		}
		relPrefix = filepath.ToSlash(rel) + "/"
	}

	res, err := gitCapture(absRoot, updateGitTimeout, nil, "status", "--porcelain", "-uall", "--", ".")
	if err != nil {
		return nil, err
	}
	if res.code != 0 {
		return nil, errors.New(firstNonEmpty(strings.TrimSpace(res.stderr), "无法检查 Git 工作区状态"))
	}
	dirty := make([]string, 0, 4)
	seen := make(map[string]struct{})
	for _, rawLine := range strings.Split(strings.ReplaceAll(res.stdout, "\r\n", "\n"), "\n") {
		if len(rawLine) < 4 {
			continue
		}
		entry := strings.TrimSpace(rawLine[3:])
		parts := strings.Split(entry, " -> ")
		for _, p := range parts {
			repoRel := normalizeSyncRelPath(strings.Trim(p, `"`))
			if relPrefix != "" {
				if !strings.HasPrefix(repoRel, relPrefix) {
					continue
				}
				repoRel = strings.TrimPrefix(repoRel, relPrefix)
			}
			if repoRel == "" {
				continue
			}
			if matchesSyncRules(repoRel, managed) && !matchesSyncRules(repoRel, exclude) {
				if _, ok := seen[repoRel]; !ok {
					seen[repoRel] = struct{}{}
					dirty = append(dirty, repoRel)
				}
			}
		}
	}
	sort.Strings(dirty)
	return dirty, nil
}

type syncStats struct {
	updated   int
	unchanged int
	removed   int
	skipped   int
}

// applyManagedSync 严格在 absDstRoot 范围内按 managed/exclude 规则镜像同步上游文件。
func applyManagedSync(absDstRoot, absSrcRoot string, managed, exclude []syncrules.Rule) (syncStats, error) {
	var stats syncStats

	// 1. 扫描上游目标版本的所有普通文件（跳过 .git 与符号链接），并记录每条显式规则是否命中。
	ruleHits := make([]int, len(managed))
	upstreamFiles := make(map[string]fs.FileMode)
	var skippedList []string

	err := filepath.WalkDir(absSrcRoot, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if current == absSrcRoot {
			return nil
		}
		if entry.Name() == ".git" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(absSrcRoot, current)
		if err != nil {
			return err
		}
		repoRel := normalizeSyncRelPath(filepath.ToSlash(rel))
		if repoRel == "" {
			return nil
		}
		matched := false
		for i, rule := range managed {
			if rule.Matches(repoRel) {
				matched = true
				ruleHits[i]++
			}
		}
		if !matched {
			return nil
		}
		if matchesSyncRules(repoRel, exclude) {
			skippedList = append(skippedList, repoRel)
			stats.skipped++
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		upstreamFiles[repoRel] = info.Mode()
		return nil
	})
	if err != nil {
		return stats, fmt.Errorf("扫描上游同步目录失败: %w", err)
	}

	// 对不含通配符的显式路径规则，如果上游一个文件都没命中且未被 exclude 豁免，给出明确错误避免静默拼写错误。
	for i, rule := range managed {
		if ruleHits[i] == 0 && !rule.HasGlob {
			base := strings.TrimSuffix(rule.Raw, "/")
			if matchesSyncRules(base, exclude) {
				continue
			}
			return stats, fmt.Errorf("上游目标版本中未找到受管路径 %q", rule.Raw)
		}
	}

	sort.Strings(skippedList)
	for _, skipped := range skippedList {
		fmt.Println(utils.FormatStatus("INFO", "跳过豁免路径: "+skipped))
	}

	// 2. 扫描本地项目目录中命中 managed 且未命中 exclude 的文件，清理上游已删除的旧受管文件。
	var dirsToPrune []string
	err = filepath.WalkDir(absDstRoot, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if current == absDstRoot {
			return nil
		}
		if entry.Name() == ".git" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// 绝不跟随符号链接深入目录或误删链接指向的外部目标。
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(absDstRoot, current)
		if err != nil {
			return err
		}
		repoRel := normalizeSyncRelPath(filepath.ToSlash(rel))
		if repoRel == "" {
			return nil
		}
		if entry.IsDir() {
			// 记录目录以便删除旧文件后清理空目录（仅当目录内真删过文件时才会尝试 Remove，非空目录不会被删）。
			dirsToPrune = append(dirsToPrune, current)
			return nil
		}
		if !matchesSyncRules(repoRel, managed) || matchesSyncRules(repoRel, exclude) {
			return nil
		}
		if _, keep := upstreamFiles[repoRel]; keep {
			return nil
		}
		safeDst, err := safeJoinWithinRoot(absDstRoot, repoRel)
		if err != nil {
			return err
		}
		if err := os.Remove(safeDst); err != nil {
			return fmt.Errorf("清理旧受管文件 %q 失败: %w", repoRel, err)
		}
		stats.removed++
		return nil
	})
	if err != nil {
		return stats, fmt.Errorf("清理本地旧受管文件失败: %w", err)
	}
	if stats.removed > 0 {
		sort.Slice(dirsToPrune, func(i, j int) bool { return len(dirsToPrune[i]) > len(dirsToPrune[j]) })
		for _, dir := range dirsToPrune {
			if dir != absDstRoot {
				_ = os.Remove(dir) // 仅在目录已空时成功，非空目录自动保留
			}
		}
	}

	// 3. 按稳定顺序将上游受管文件安全写入本地项目目录。
	sortedPaths := make([]string, 0, len(upstreamFiles))
	for repoRel := range upstreamFiles {
		sortedPaths = append(sortedPaths, repoRel)
	}
	sort.Strings(sortedPaths)
	for _, repoRel := range sortedPaths {
		srcFile := filepath.Join(absSrcRoot, filepath.FromSlash(repoRel))
		dstFile, err := safeJoinWithinRoot(absDstRoot, repoRel)
		if err != nil {
			return stats, err
		}
		changed, err := copySyncFile(srcFile, dstFile, upstreamFiles[repoRel])
		if err != nil {
			return stats, err
		}
		if changed {
			stats.updated++
		} else {
			stats.unchanged++
		}
	}
	return stats, nil
}

// safeJoinWithinRoot 保证 repoRel 解析后的最终磁盘路径严格位于 absRoot 之内，
// 拒绝任何路径穿越、.git 目录访问以及已存在的符号链接逃逸。
func safeJoinWithinRoot(absRoot, repoRel string) (string, error) {
	cleaned := normalizeSyncRelPath(repoRel)
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("拒绝越界路径 %q", repoRel)
	}
	if cleaned == ".git" || strings.HasPrefix(cleaned, ".git/") {
		return "", fmt.Errorf("拒绝修改 .git 目录内的路径 %q", repoRel)
	}
	rootClean := filepath.Clean(absRoot)
	target := filepath.Join(rootClean, filepath.FromSlash(cleaned))
	rel, err := filepath.Rel(rootClean, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("路径 %q 超出项目根目录 %s", repoRel, rootClean)
	}

	// 检查沿途所有已存在路径段及目标自身，禁止通过符号链接写入或删除项目外部文件。
	segments := strings.Split(cleaned, "/")
	cursor := rootClean
	for _, seg := range segments {
		cursor = filepath.Join(cursor, seg)
		info, statErr := os.Lstat(cursor)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				break
			}
			return "", fmt.Errorf("检查目标路径 %q 失败: %w", cursor, statErr)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("拒绝通过符号链接操作路径 %q（安全保护）", repoRel)
		}
	}
	return target, nil
}

// copySyncFile 将 srcPath 复制到 dstPath；若目标文件内容已完全一致则跳过写入，
// 保留原修改时间以避免触发不必要的防病毒锁文件与 CMake 全量重编。
func copySyncFile(srcPath, dstPath string, mode fs.FileMode) (bool, error) {
	srcBytes, err := os.ReadFile(srcPath)
	if err != nil {
		return false, err
	}
	if dstBytes, readErr := os.ReadFile(dstPath); readErr == nil && bytes.Equal(dstBytes, srcBytes) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return false, fmt.Errorf("创建目录 %s 失败: %w", filepath.Dir(dstPath), err)
	}
	perm := mode.Perm()
	if perm == 0 {
		perm = 0o644
	}
	if err := os.WriteFile(dstPath, srcBytes, perm); err != nil {
		return false, err
	}
	return true, nil
}

func normalizeSyncRelPath(raw string) string {
	trimmed := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	trimmed = strings.TrimPrefix(trimmed, "./")
	trimmed = strings.TrimSuffix(trimmed, "/")
	if trimmed == "" || trimmed == "." {
		return ""
	}
	return path.Clean(trimmed)
}

func samePath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if strings.EqualFold(ca, cb) {
		if resolvedA, err := filepath.EvalSymlinks(ca); err == nil {
			ca = resolvedA
		}
		if resolvedB, err := filepath.EvalSymlinks(cb); err == nil {
			cb = resolvedB
		}
		return strings.EqualFold(ca, cb)
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

package commands

// sync.go 实现 ega sync：依据 egaproject.toml 中的 [forge] 与 [sync] 声明，
// 使用锚定项目根目录的类 .gitignore 路径规则（支持 dir/、单文件、*、?、**），
// 从上游 EGA-Forge 仓库拉取指定稳定版本并镜像同步受管路径（managed），跳过豁免路径（exclude），
// 同步成功后原地更新 [forge].version；业务目录与项目外部文件绝不触碰。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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
)

const (
	// updateCheckInterval 是检查成功后的缓存有效期。
	updateCheckInterval = 24 * time.Hour
	// updateCheckFailureInterval 是检查失败后的重试间隔：失败也要记缓存，
	// 否则每次命令退出前都会重付一次网络超时。
	updateCheckFailureInterval = 6 * time.Hour
	// updateCheckTimeout 只约束命令结束后的顺带检查。
	updateCheckTimeout = 2 * time.Second
	updateGitTimeout   = 30 * time.Second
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

// gitText 执行一条必须成功的 git 命令，返回去掉首尾空白的标准输出。
func gitText(directory string, arguments ...string) (string, error) {
	result, err := gitCapture(directory, updateGitTimeout, nil, arguments...)
	if err != nil {
		return "", err
	}
	if result.code != 0 {
		message := strings.TrimSpace(result.stderr)
		if message == "" {
			message = "git " + strings.Join(arguments, " ") + " 执行失败"
		}
		return "", errors.New(message)
	}
	return strings.TrimSpace(result.stdout), nil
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

// gitPath 把 --git-path 的相对结果补成绝对路径。
func gitPath(root, name string) (string, error) {
	value, err := gitText(root, "rev-parse", "--git-path", name)
	if err != nil {
		return "", err
	}
	if filepath.IsAbs(value) {
		return value, nil
	}
	return filepath.Join(root, value), nil
}

type updateCheckCache struct {
	CheckedAt int64  `json:"checkedAt"`
	Latest    string `json:"latest,omitempty"`
	// Failed 表示上次检查没走通（网络或更新源问题），下次按短间隔重试。
	Failed bool `json:"failed,omitempty"`
}

func shouldCheckForUpdate(root string) (bool, string, error) {
	file, err := gitPath(root, "ega/update-check.json")
	if err != nil {
		return false, "", err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return true, file, nil
	}
	var cache updateCheckCache
	if err := json.Unmarshal(data, &cache); err != nil || cache.CheckedAt <= 0 {
		return true, file, nil
	}
	interval := updateCheckInterval
	if cache.Failed {
		interval = updateCheckFailureInterval
	}
	if time.Since(time.UnixMilli(cache.CheckedAt)) < interval {
		return false, file, nil
	}
	return true, file, nil
}

// writeUpdateCheckCache 记录本次检查时刻，成功与失败都要写。
func writeUpdateCheckCache(file string, cache updateCheckCache) {
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(file), 0o755) != nil {
		return
	}
	_ = os.WriteFile(file, append(data, '\n'), 0o644)
}

// CheckForUpdate 在命令执行完之后顺带提示 EGA-Forge 新版本；任何失败都不影响正常命令。
func CheckForUpdate(root string) {
	manifest, err := config.LoadManifest(root)
	if err != nil || manifest.Project.Type == config.ProjectTypeForge {
		return
	}
	needed, file, err := shouldCheckForUpdate(root)
	if err != nil || !needed {
		return
	}
	url := manifest.UpstreamURL()
	latest, checkErr := latestStableTagWithin(root, url, updateCheckTimeout)
	if checkErr != nil {
		writeUpdateCheckCache(file, updateCheckCache{CheckedAt: time.Now().UnixMilli(), Failed: true})
		return
	}
	writeUpdateCheckCache(file, updateCheckCache{CheckedAt: time.Now().UnixMilli(), Latest: latest})
	current, currentOK := parseVersionTag(manifest.Forge.Version)
	available, availableOK := parseVersionTag(latest)
	if currentOK && availableOK && compareVersionTags(available, current) > 0 {
		fmt.Fprintf(os.Stderr, "\nEGA-Forge 有新版本 %s（当前 %s）。运行 ega sync 同步受管文件。\n", latest, manifest.Forge.Version)
	}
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

	targetTag, err := resolveSyncTargetTag(tags, opts.RequestedVersion)
	if err != nil {
		return err
	}

	currentParsed, currentOK := parseVersionTag(manifest.Forge.Version)
	if !opts.Force && currentOK && compareVersionTags(targetTag, currentParsed) <= 0 {
		return fmt.Errorf("当前项目版本 %s 已是目标版本或更新版本（目标 %s）；如需强制重拉请加 --force。", manifest.Forge.Version, targetTag.name)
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

	stagingDir, err := fetchUpstreamTagToTemp(url, targetTag.name)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	stats, err := applyManagedSync(absRoot, stagingDir, managedRules, excludeRules)
	if err != nil {
		return err
	}

	if err := config.UpdateManifestForgeVersion(absRoot, targetTag.name); err != nil {
		return err
	}

	fmt.Println(utils.FormatStatus("OK", fmt.Sprintf(
		"已同步受管路径到 %s（更新 %d 个文件，未变更 %d 个，清理 %d 个旧文件，跳过 %d 个豁免文件）",
		targetTag.name, stats.updated, stats.unchanged, stats.removed, stats.skipped,
	)))
	return nil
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

// syncRule 是一条锚定项目根目录的类 .gitignore 路径匹配规则。
// 支持：
//   - "dir/"         匹配 dir 下任意层级的文件
//   - "a/b.txt"      精确匹配项目根下的 a/b.txt
//   - "*", "?", "[]" 单层路径段通配（不跨 '/'）
//   - "**"           跨零层或多层目录通配
type syncRule struct {
	raw     string
	dirOnly bool
	hasGlob bool
	pattern string // 规范化后的 POSIX 相对模式
	regex   *regexp.Regexp
}

func compileSyncRules(rawRules []string) ([]syncRule, error) {
	rules := make([]syncRule, 0, len(rawRules))
	for _, raw := range rawRules {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "\\") {
			return nil, fmt.Errorf("规则 %q 必须使用 POSIX 正斜杠 '/'", raw)
		}
		if strings.HasPrefix(trimmed, "/") || filepath.IsAbs(trimmed) || (len(trimmed) >= 2 && trimmed[1] == ':') {
			return nil, fmt.Errorf("规则 %q 必须是相对项目根目录的路径", raw)
		}
		dirOnly := strings.HasSuffix(trimmed, "/")
		cleaned := path.Clean(strings.TrimSuffix(trimmed, "/"))
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return nil, fmt.Errorf("规则 %q 不能指向项目根目录之外", raw)
		}
		if cleaned == ".git" || strings.HasPrefix(cleaned, ".git/") {
			return nil, fmt.Errorf("规则 %q 不能包含 .git 目录", raw)
		}
		pattern := cleaned
		if dirOnly {
			pattern = cleaned + "/**"
		}
		re, err := globPatternToRegexp(pattern)
		if err != nil {
			return nil, fmt.Errorf("规则 %q 语法无效: %w", raw, err)
		}
		rules = append(rules, syncRule{
			raw:     trimmed,
			dirOnly: dirOnly,
			hasGlob: strings.ContainsAny(cleaned, "*?["),
			pattern: pattern,
			regex:   re,
		})
	}
	return rules, nil
}

// globPatternToRegexp 将锚定项目根目录的 POSIX glob 模式编译为正则表达式。
func globPatternToRegexp(pattern string) (*regexp.Regexp, error) {
	var builder strings.Builder
	builder.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		ch := pattern[i]
		switch ch {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				// 消费所有连续 '*'
				for i+1 < len(pattern) && pattern[i+1] == '*' {
					i++
				}
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					// "**/" 匹配零层或多层目录
					i++
					builder.WriteString("(?:.*/)?")
				} else {
					// 末尾或非斜杠后的 "**" 匹配任意字符
					builder.WriteString(".*")
				}
			} else {
				builder.WriteString("[^/]*")
			}
		case '?':
			builder.WriteString("[^/]")
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end < 0 {
				return nil, fmt.Errorf("字符类 '[' 未闭合")
			}
			classBody := pattern[i+1 : i+1+end]
			if strings.HasPrefix(classBody, "!") {
				classBody = "^" + classBody[1:]
			}
			builder.WriteString("[" + classBody + "]")
			i += end + 1
		default:
			builder.WriteString(regexp.QuoteMeta(string(ch)))
		}
	}
	builder.WriteString("$")
	return regexp.Compile(builder.String())
}

func (r syncRule) matches(repoRel string) bool {
	return r.regex.MatchString(repoRel)
}

func matchesSyncRules(repoRel string, rules []syncRule) bool {
	normalized := normalizeSyncRelPath(repoRel)
	if normalized == "" {
		return false
	}
	for _, rule := range rules {
		if rule.matches(normalized) {
			return true
		}
	}
	return false
}

// dirtyManagedFiles 返回本地 Git 工作区中位于 managed 内但不在 exclude 中的未提交变更路径。
// 所有路径均严格相对项目根 absRoot 解析（显式传入 --show-toplevel 校验，不依赖 CWD）。
func dirtyManagedFiles(absRoot string, managed, exclude []syncRule) ([]string, error) {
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
func applyManagedSync(absDstRoot, absSrcRoot string, managed, exclude []syncRule) (syncStats, error) {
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
			if rule.matches(repoRel) {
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
		if ruleHits[i] == 0 && !rule.hasGlob {
			base := strings.TrimSuffix(rule.raw, "/")
			if matchesSyncRules(base, exclude) {
				continue
			}
			return stats, fmt.Errorf("上游目标版本中未找到受管路径 %q", rule.raw)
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

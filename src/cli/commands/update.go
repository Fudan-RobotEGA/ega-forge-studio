package commands

// update.go 实现 ega update：把官方稳定版本合并到当前分支。
//
// 行为与旧 TypeScript 版（已随 _tools/host 删除）的 updater.ts 对齐：工作区必须干净、优先使用 upstream 远程、
// 只接受 vMAJOR.MINOR.PATCH 标签、合并前保存 backup ref、冲突后由 --continue /
// --abort 收尾，检查结果缓存在 .git/ega/update-check.json（24 小时）。
//
// 与 TS 版唯一的差异在合并成功之后：TS 版直接 npm run build 重建 Host CLI，Go 版
// 改为下载该标签对应的 Release 资产（见 utils/update_release.go），用户既不需要 Go 也不需要
// Node 工具链：更新只替换根目录的二进制，前端依赖由开发者在 _tools/studio/src/studio/frontend
// 自行安装。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/src/cli/utils"
)

const (
	// updateCheckInterval 是检查成功后的缓存有效期。
	updateCheckInterval = 24 * time.Hour
	// updateCheckFailureInterval 是检查失败后的重试间隔：失败也要记缓存，
	// 否则每次命令退出前都会重付一次网络超时（更新源在慢路径上要 9 秒）。
	updateCheckFailureInterval = 6 * time.Hour
	// updateCheckTimeout 只约束命令结束后的顺带检查：它是提示性的，
	// 不值得让每条命令都为此等待整段 git 超时。
	updateCheckTimeout = 2 * time.Second
	updateGitTimeout   = 15 * time.Second
)

// installCLIAfterUpdate 是更新成功后的安装步骤，测试可替换以保持离线。
var installCLIAfterUpdate = utils.InstallCLIAfterUpdate

// NewUpdateCommand 创建项目更新命令，version 为当前 CLI 的构建版本。
func NewUpdateCommand(settings *utils.Options, version string) *cobra.Command {
	var yes bool
	var continueMerge bool
	var abort bool
	command := &cobra.Command{
		Use:   "update [version]",
		Short: "检查并将官方稳定版本合并到当前分支",
		Args:  cobra.MaximumNArgs(1),
		Example: strings.Join([]string{
			"  ega update",
			"  ega update v0.2.0",
			"  ega update --continue",
			"  ega update --abort",
		}, "\n"),
		RunE: func(_ *cobra.Command, arguments []string) error {
			if continueMerge && abort {
				return errors.New("--continue 和 --abort 不能同时使用。")
			}
			root, err := utils.ProjectRoot(settings)
			if err != nil {
				return err
			}
			switch {
			case continueMerge:
				return continueUpdate(root)
			case abort:
				return abortUpdate(root)
			default:
				requested := ""
				if len(arguments) > 0 {
					requested = arguments[0]
				}
				return updateProject(root, version, yes, requested)
			}
		},
	}
	command.Flags().BoolVar(&yes, "yes", false, "跳过确认提示，适用于自动化")
	command.Flags().BoolVar(&continueMerge, "continue", false, "解决冲突后完成更新合并")
	command.Flags().BoolVar(&abort, "abort", false, "放弃更新并恢复到合并前状态")
	return command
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

// hasPendingMerge 判断仓库是否停在一次未完成的合并上。
func hasPendingMerge(root string) (bool, error) {
	result, err := gitCapture(root, updateGitTimeout, nil, "rev-parse", "-q", "--verify", "MERGE_HEAD")
	if err != nil {
		return false, err
	}
	return result.code == 0, nil
}

func remoteURL(root, remote string) (string, error) {
	result, err := gitCapture(root, updateGitTimeout, nil, "remote", "get-url", remote)
	if err != nil || result.code != 0 {
		return "", err
	}
	return strings.TrimSpace(result.stdout), nil
}

// updateRemote 选择更新源：自定义克隆用 upstream，官方克隆用 origin。
func updateRemote(root string) (string, string, error) {
	for _, remote := range []string{"upstream", "origin"} {
		url, err := remoteURL(root, remote)
		if err != nil {
			return "", "", err
		}
		if url != "" {
			return remote, url, nil
		}
	}
	return "", "", errors.New("找不到 upstream 或 origin。请先通过 `bash _tools/setup.bash --prepare` 配置更新源。")
}

type versionTag struct {
	name                string
	major, minor, patch int
}

var versionTagPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

func parseVersionTag(value string) (versionTag, bool) {
	match := versionTagPattern.FindStringSubmatch(value)
	if match == nil {
		return versionTag{}, false
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	patch, _ := strconv.Atoi(match[3])
	return versionTag{name: value, major: major, minor: minor, patch: patch}, true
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

// latestStableTag 通过 ls-remote 取更新源上的最高稳定标签；没有稳定标签时返回空串。
func latestStableTag(root, url string) (string, error) {
	return latestStableTagWithin(root, url, updateGitTimeout)
}

// latestStableTagWithin 是 latestStableTag 的带超时版本。
func latestStableTagWithin(root, url string, timeout time.Duration) (string, error) {
	sshCommand := os.Getenv("GIT_SSH_COMMAND")
	if sshCommand != "" {
		sshCommand += " -o BatchMode=yes"
	} else {
		sshCommand = "ssh -o BatchMode=yes"
	}
	environment := []string{"GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=" + sshCommand}
	result, err := gitCapture(root, timeout, environment, "ls-remote", "--tags", "--refs", url)
	if err != nil {
		return "", err
	}
	if result.code != 0 {
		message := strings.TrimSpace(result.stderr)
		if message == "" {
			message = "无法读取更新仓库的版本标签"
		}
		return "", errors.New(message)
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
	if len(tags) == 0 {
		return "", nil
	}
	sort.Slice(tags, func(left, right int) bool { return compareVersionTags(tags[left], tags[right]) < 0 })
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

// writeUpdateCheckCache 记录本次检查时刻，成功与失败都要写：缓存缺失或过期时
// 每条命令都会重跑一次网络检查，那才是真正让命令退出变慢的原因。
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

// CheckForUpdate 在命令执行完之后顺带提示新版本；任何失败都不影响正常命令。
func CheckForUpdate(root, currentVersion string) {
	needed, file, err := shouldCheckForUpdate(root)
	if err != nil || !needed {
		return
	}
	_, url, err := updateRemote(root)
	if err != nil || url == "" {
		writeUpdateCheckCache(file, updateCheckCache{CheckedAt: time.Now().UnixMilli(), Failed: true})
		return
	}
	latest, checkErr := latestStableTagWithin(root, url, updateCheckTimeout)
	if checkErr != nil {
		writeUpdateCheckCache(file, updateCheckCache{CheckedAt: time.Now().UnixMilli(), Failed: true})
		return
	}
	writeUpdateCheckCache(file, updateCheckCache{CheckedAt: time.Now().UnixMilli(), Latest: latest})
	current, currentOK := parseVersionTag(currentVersion)
	available, availableOK := parseVersionTag(latest)
	if currentOK && availableOK && compareVersionTags(available, current) > 0 {
		fmt.Fprintf(os.Stderr, "\nEGA Forge 有新版本 %s（当前 %s）。运行 ega update 查看并合并更新。\n", latest, currentVersion)
	}
}

// currentTag 返回 HEAD 上的精确标签；不是打标签提交时返回空串。
func currentTag(root string) (string, error) {
	result, err := gitCapture(root, updateGitTimeout, nil, "describe", "--tags", "--exact-match", "HEAD")
	if err != nil || result.code != 0 {
		return "", err
	}
	return strings.TrimSpace(result.stdout), nil
}

func requireCleanWorktree(root string) error {
	status, err := gitText(root, "status", "--porcelain")
	if err != nil {
		return err
	}
	if status != "" {
		return errors.New("工作区有未提交的修改。请先提交或保存修改，再运行更新。")
	}
	return nil
}

func stdinIsTTY() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func promptToUpdate(tag, current string) (bool, error) {
	if !stdinIsTTY() || !utils.StdoutIsTTY() {
		return false, errors.New("非交互终端请使用 `ega update --yes` 确认合并。")
	}
	fmt.Printf("将 %s 合并到当前分支（当前版本 %s）。继续？[y/N] ", tag, current)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return false, nil
	}
	answer := strings.TrimSpace(line)
	return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"), nil
}

func createBackupRef(root string) (string, error) {
	head, err := gitText(root, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	stamp := strings.NewReplacer(":", "-", ".", "-").Replace(time.Now().UTC().Format("2006-01-02T15:04:05.000Z"))
	ref := "refs/ega/update-backups/" + stamp
	if _, err := gitText(root, "update-ref", ref, head); err != nil {
		return "", err
	}
	return ref, nil
}

func updateStatePath(root string) (string, error) {
	return gitPath(root, "ega/update-in-progress.json")
}

type updateStateFile struct {
	Tag string `json:"tag"`
}

// finishUpdate 清理更新状态文件，然后把该标签的 CLI 装到仓库根目录。
// 更新只替换二进制：前端依赖属于开发者构建流程，用户不需要 Node 工具链。
func finishUpdate(root string) error {
	state, err := updateStatePath(root)
	if err != nil {
		return err
	}
	tag := ""
	if data, readError := os.ReadFile(state); readError == nil {
		var value updateStateFile
		if json.Unmarshal(data, &value) == nil {
			tag = value.Tag
		}
	}
	defer func() { _ = os.Remove(state) }()
	fmt.Println("更新完成。")
	installCLIAfterUpdate(root, tag)
	return nil
}

func updateProject(root, currentVersion string, yes bool, requestedVersion string) error {
	if err := requireCleanWorktree(root); err != nil {
		return err
	}
	pending, err := hasPendingMerge(root)
	if err != nil {
		return err
	}
	if pending {
		return errors.New("当前已有未完成的合并，请先运行 `ega update --continue` 或 `ega update --abort`。")
	}
	remote, url, err := updateRemote(root)
	if err != nil {
		return err
	}
	latest, err := latestStableTag(root, url)
	if err != nil {
		return err
	}
	if latest == "" {
		return fmt.Errorf("更新源 %s 没有稳定版本标签。", remote)
	}
	tag := latest
	if requested := strings.TrimPrefix(requestedVersion, "refs/tags/"); requested != "" {
		tag = requested
	}
	if _, ok := parseVersionTag(tag); !ok {
		return fmt.Errorf("版本标签格式无效：%s（应为 vMAJOR.MINOR.PATCH）", tag)
	}
	if _, err := gitText(root, "fetch", "--no-tags", remote, "refs/tags/"+tag+":refs/tags/"+tag); err != nil {
		return err
	}
	current := currentVersion
	if value, err := currentTag(root); err == nil && value != "" {
		current = value
	}
	currentParsed, currentOK := parseVersionTag(current)
	targetParsed, targetOK := parseVersionTag(tag)
	if currentOK && targetOK && compareVersionTags(targetParsed, currentParsed) <= 0 {
		return fmt.Errorf("当前版本 %s 已是该版本或更新版本，无需合并 %s。", current, tag)
	}
	if !yes {
		confirmed, err := promptToUpdate(tag, current)
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Println("已取消更新。")
			return nil
		}
	}
	backup, err := createBackupRef(root)
	if err != nil {
		return err
	}
	fmt.Println("已保存更新前版本：" + backup)
	state, err := updateStatePath(root)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(state), 0o755); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(updateStateFile{Tag: tag}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(state, append(payload, '\n'), 0o644); err != nil {
		return err
	}
	merge, err := gitCapture(root, updateGitTimeout, nil, "-c", "core.editor=true", "merge", "--no-edit", tag)
	if err != nil {
		return err
	}
	if text := strings.TrimSpace(merge.stdout); text != "" {
		fmt.Println(text)
	}
	if merge.code == 0 {
		return finishUpdate(root)
	}
	message := strings.TrimSpace(merge.stderr)
	if message != "" {
		fmt.Fprintln(os.Stderr, message)
	}
	conflicted, err := hasPendingMerge(root)
	if err != nil {
		return err
	}
	if !conflicted {
		_ = os.Remove(state)
		if message == "" {
			message = "Git 无法开始更新合并。"
		}
		return errors.New(message)
	}
	fmt.Fprintf(os.Stderr, "更新遇到冲突。原分支的更新前版本保存在 %s。解决冲突并暂存后运行 ega update --continue 完成；放弃则运行 ega update --abort。\n", backup)
	return errors.New("更新尚未完成，仓库处于 Git 合并冲突状态。")
}

func continueUpdate(root string) error {
	pending, err := hasPendingMerge(root)
	if err != nil {
		return err
	}
	if !pending {
		return errors.New("没有待继续的更新合并。")
	}
	unresolved, err := gitText(root, "diff", "--name-only", "--diff-filter=U")
	if err != nil {
		return err
	}
	if unresolved != "" {
		return fmt.Errorf("仍有未解决的冲突文件：\n%s\n解决后暂存这些文件，再运行 ega update --continue。", unresolved)
	}
	if _, err := gitText(root, "-c", "core.editor=true", "merge", "--continue"); err != nil {
		return err
	}
	return finishUpdate(root)
}

func abortUpdate(root string) error {
	pending, err := hasPendingMerge(root)
	if err != nil {
		return err
	}
	if !pending {
		return errors.New("没有待中止的更新合并。")
	}
	if _, err := gitText(root, "merge", "--abort"); err != nil {
		return err
	}
	if state, err := updateStatePath(root); err == nil {
		_ = os.Remove(state)
	}
	fmt.Println("已中止更新合并，恢复到更新前状态。")
	return nil
}

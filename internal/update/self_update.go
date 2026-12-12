// Package update 提供 CLI 与 Studio 共用的版本查询、缓存与发布包校验。
package update

// self_update.go 实现 ega update 的核心下载、校验与原子替换逻辑。
//
// 从公开仓库 Fudan-RobotEGA/ega-forge-studio 的 GitHub Release 获取最新或指定标签，
// 下载对应平台的带后缀资产（ega-windows-amd64.exe、ega-linux-amd64、ega-darwin-arm64、
// ega-studio-windows-amd64.exe）以及 checksums.txt，经 SHA-256、文件头魔数与
// 冒烟校验后原子替换本地二进制。

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	selfUpdateRepository   = "Fudan-RobotEGA/ega-forge-studio"
	selfUpdateUserAgent    = "ega-cli"
	minimumCLIAssetSize    = 1 << 20
	releaseDownloadTimeout = 2 * time.Minute
)

var (
	// 这些变量可在测试中替换，避免单元测试访问外网或依赖真实文件大小。
	selfUpdateAPIBase       = "https://api.github.com/repos/" + selfUpdateRepository
	selfUpdateLatestPageURL = "https://github.com/" + selfUpdateRepository + "/releases/latest"
	selfUpdateDownloadBase  = "https://github.com/" + selfUpdateRepository + "/releases/download"
	selfUpdateMinAssetSize  = int64(minimumCLIAssetSize)
	selfUpdateHTTPTimeout   = releaseDownloadTimeout
	selfUpdateSmokeTest     = verifyStagedCLIVersion
)

var releaseTagPattern = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
var strictSemverPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-[0-9A-Za-z.-]+)?$`)

// SelfUpdateCLIAsset 返回指定平台与架构对应的 CLI 发布资产名。
func SelfUpdateCLIAsset(goos, goarch string) (string, bool) {
	switch goos + "/" + goarch {
	case "windows/amd64":
		return "ega-windows-amd64.exe", true
	case "linux/amd64":
		return "ega-linux-amd64", true
	case "darwin/arm64":
		return "ega-darwin-arm64", true
	default:
		return "", false
	}
}

// SelfUpdateStudioAsset 返回指定平台与架构对应的 Studio 桌面端发布资产名。
func SelfUpdateStudioAsset(goos, goarch string) (string, bool) {
	if goos == "windows" && goarch == "amd64" {
		return "ega-studio-windows-amd64.exe", true
	}
	return "", false
}

// EGAHomeDir 返回用户的 ~/.ega 根目录（支持 EGA_HOME 环境变量覆盖）。
func EGAHomeDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("EGA_HOME")); override != "" {
		return override, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法确定用户主目录：%w", err)
	}
	return filepath.Join(home, ".ega"), nil
}

// CleanupOldExecutable 静默清理上次 Windows 自我更新残留的 .old 文件。
func CleanupOldExecutable() {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return
	}
	_ = os.Remove(exe + ".old")
}

// NormalizeReleaseTag 将版本号规范为 vMAJOR.MINOR.PATCH 形式。
func NormalizeReleaseTag(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("版本号不能为空")
	}
	if !strings.HasPrefix(trimmed, "v") {
		trimmed = "v" + trimmed
	}
	if !releaseTagPattern.MatchString(trimmed) {
		return "", fmt.Errorf("无效的版本号 %q，应为 vX.Y.Z 形式（如 v0.4.3）", raw)
	}
	return trimmed, nil
}

// CompareSemver 比较两个语义化版本号（current 与 target），返回 -1、0 或 1。
// 带预发布后缀的版本（如 0.4.3-dev）视为低于同号正式版（0.4.3）。
func CompareSemver(current, target string) (int, bool) {
	cParts, cPre, ok1 := parseSemverParts(current)
	tParts, tPre, ok2 := parseSemverParts(target)
	if !ok1 || !ok2 {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if cParts[i] < tParts[i] {
			return -1, true
		}
		if cParts[i] > tParts[i] {
			return 1, true
		}
	}
	switch {
	case cPre && !tPre:
		return -1, true
	case !cPre && tPre:
		return 1, true
	default:
		return 0, true
	}
}

func parseSemverParts(value string) ([3]int, bool, bool) {
	trimmed := strings.TrimSpace(value)
	match := strictSemverPattern.FindStringSubmatch(trimmed)
	if match == nil {
		return [3]int{}, false, false
	}
	major, _ := strconv.Atoi(match[1])
	minor, _ := strconv.Atoi(match[2])
	patch, _ := strconv.Atoi(match[3])
	isPrerelease := strings.Contains(trimmed, "-")
	return [3]int{major, minor, patch}, isPrerelease, true
}

// ResolveSelfUpdateTag 解析目标发布标签；requested 为空时优先通过 GitHub
// releases/latest 重定向解析（避免触发 api.github.com 匿名限流），失败再退回 REST API。
func ResolveSelfUpdateTag(requested string) (string, error) {
	if strings.TrimSpace(requested) != "" {
		return NormalizeReleaseTag(requested)
	}
	return ResolveSelfUpdateTagWithin(selfUpdateHTTPTimeout)
}

// ResolveSelfUpdateTagWithin 在指定超时内解析最新稳定 Release 标签，供后台静默更新检查使用。
func ResolveSelfUpdateTagWithin(timeout time.Duration) (string, error) {
	if timeout <= 0 {
		timeout = selfUpdateHTTPTimeout
	}
	if selfUpdateLatestPageURL != "" && selfUpdateAPIBase == "https://api.github.com/repos/"+selfUpdateRepository {
		if tag, ok := resolveLatestTagByRedirectWithin(selfUpdateLatestPageURL, timeout); ok {
			return tag, nil
		}
	}
	client := &http.Client{Timeout: timeout}
	request, err := http.NewRequest(http.MethodGet, selfUpdateAPIBase+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", selfUpdateUserAgent)
	request.Header.Set("Accept", "application/vnd.github+json")
	if token := envReleaseToken(); token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("查询最新版本失败：%w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("查询最新版本失败：HTTP %d", response.StatusCode)
	}
	var payload struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		return "", fmt.Errorf("解析最新版本响应失败：%w", err)
	}
	tag := strings.TrimSpace(payload.TagName)
	if tag == "" {
		return "", errors.New("GitHub Release 响应缺少 tag_name")
	}
	return tag, nil
}

func resolveLatestTagByRedirectWithin(latestURL string, timeout time.Duration) (string, bool) {
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	request, err := http.NewRequest(http.MethodHead, latestURL, nil)
	if err != nil {
		return "", false
	}
	request.Header.Set("User-Agent", selfUpdateUserAgent)
	response, err := client.Do(request)
	if err != nil {
		return "", false
	}
	defer func() { _ = response.Body.Close() }()
	location := strings.TrimSpace(response.Header.Get("Location"))
	idx := strings.Index(location, "/releases/tag/")
	if idx < 0 {
		return "", false
	}
	tag := location[idx+len("/releases/tag/"):]
	if cut := strings.IndexAny(tag, "?#"); cut >= 0 {
		tag = tag[:cut]
	}
	tag = strings.TrimSpace(tag)
	return tag, tag != ""
}

func envReleaseToken() string {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

// FetchReleaseChecksums 下载并解析指定标签下的 checksums.txt。
func FetchReleaseChecksums(tag string) (map[string]string, error) {
	url := fmt.Sprintf("%s/%s/checksums.txt", selfUpdateDownloadBase, tag)
	client := &http.Client{Timeout: selfUpdateHTTPTimeout}
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", selfUpdateUserAgent)
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("下载 checksums.txt 失败：%w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载 checksums.txt 失败：HTTP %d（%s）", response.StatusCode, url)
	}
	return ParseChecksums(response.Body)
}

// ParseChecksums 解析标准 sha256sum 格式的校验清单。
func ParseChecksums(reader io.Reader) (map[string]string, error) {
	result := make(map[string]string)
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if len(sum) == 64 {
			result[name] = sum
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("读取 checksums.txt 失败：%w", err)
	}
	if len(result) == 0 {
		return nil, errors.New("checksums.txt 为空或格式无效")
	}
	return result, nil
}

// SelfUpdateAssetOptions 描述单个二进制资产的更新参数。
type SelfUpdateAssetOptions struct {
	Tag          string
	AssetName    string
	ExpectedHash string
	TargetPath   string
	CacheDir     string
	GOOS         string
	SmokeVersion bool
}

// DownloadAndInstallSelfUpdate 下载、校验并原子替换单个二进制资产。
func DownloadAndInstallSelfUpdate(opts SelfUpdateAssetOptions) error {
	if opts.ExpectedHash == "" {
		return fmt.Errorf("checksums.txt 中缺少 %s 的 SHA-256 记录", opts.AssetName)
	}
	targetDir := filepath.Dir(opts.TargetPath)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("创建目标目录失败：%w", err)
	}
	stageDir := opts.CacheDir
	if stageDir == "" {
		stageDir = targetDir
	}
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return fmt.Errorf("创建缓存目录失败：%w", err)
	}

	staged := filepath.Join(stageDir, stagedAssetName(opts.AssetName))
	_ = os.Remove(staged)
	defer func() { _ = os.Remove(staged) }()

	url := fmt.Sprintf("%s/%s/%s", selfUpdateDownloadBase, opts.Tag, opts.AssetName)
	if err := downloadSelfUpdateFile(url, staged); err != nil {
		return err
	}
	if err := verifyFileSHA256(staged, opts.ExpectedHash); err != nil {
		return err
	}
	if err := verifyExecutableBinary(staged, opts.AssetName, opts.GOOS); err != nil {
		return err
	}
	if opts.GOOS != "windows" {
		if err := os.Chmod(staged, 0o755); err != nil {
			return fmt.Errorf("设置可执行权限失败：%w", err)
		}
	}
	if opts.GOOS == "darwin" {
		_ = exec.Command("xattr", "-d", "com.apple.quarantine", staged).Run()
	}
	if opts.SmokeVersion && selfUpdateSmokeTest != nil {
		expectedVersion := strings.TrimPrefix(opts.Tag, "v")
		if err := selfUpdateSmokeTest(staged, expectedVersion); err != nil {
			return err
		}
	}

	// 若缓存目录与目标不在同一挂载点/盘符，退回在目标同目录暂存以保证 os.Rename 成功。
	if err := replaceExecutable(opts.TargetPath, staged); err != nil {
		localStaged := opts.TargetPath + ".new"
		if copyErr := copyFile(staged, localStaged); copyErr == nil {
			if opts.GOOS != "windows" {
				_ = os.Chmod(localStaged, 0o755)
			}
			if retryErr := replaceExecutable(opts.TargetPath, localStaged); retryErr == nil {
				return nil
			}
			_ = os.Remove(localStaged)
		}
		return err
	}
	return nil
}

func downloadSelfUpdateFile(url, destination string) error {
	client := &http.Client{Timeout: selfUpdateHTTPTimeout}
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", selfUpdateUserAgent)
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("下载 %s 失败：%w", url, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 %s 失败：HTTP %d", url, response.StatusCode)
	}
	return writeBody(response.Body, destination)
}

func verifyFileSHA256(path, expected string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return fmt.Errorf("计算 SHA-256 失败：%w", err)
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != strings.ToLower(expected) {
		return fmt.Errorf("%s SHA-256 校验失败（期望 %s，实际 %s）", filepath.Base(path), expected, actual)
	}
	return nil
}

func verifyExecutableBinary(path, asset, targetOS string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() < selfUpdateMinAssetSize {
		return fmt.Errorf("下载到的 %s 只有 %d 字节，不是有效的发布资产", asset, info.Size())
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	var magic [4]byte
	_, readErr := io.ReadFull(file, magic[:])
	_ = file.Close()
	if readErr != nil {
		return fmt.Errorf("无法读取 %s 文件头：%w", asset, readErr)
	}
	switch targetOS {
	case "windows":
		if magic[0] != 'M' || magic[1] != 'Z' {
			return fmt.Errorf("%s 不是有效的 Windows 可执行文件", asset)
		}
	case "linux":
		if magic[0] != 0x7f || magic[1] != 'E' || magic[2] != 'L' || magic[3] != 'F' {
			return fmt.Errorf("%s 不是有效的 Linux ELF 可执行文件", asset)
		}
	case "darwin":
		header := binary.BigEndian.Uint32(magic[:])
		switch header {
		case 0xfeedfacf, 0xcffaedfe, 0xcafebabe, 0xbebafeca:
		default:
			return fmt.Errorf("%s 不是有效的 macOS Mach-O 可执行文件", asset)
		}
	}
	return nil
}

func verifyStagedCLIVersion(stagedPath, expectedVersion string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, stagedPath, "version")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("新版本 EGA-CLI 冒烟校验失败：%w（%s）", err, strings.TrimSpace(out.String()))
	}
	output := strings.TrimSpace(out.String())
	return verifyCLIVersionOutput(output, expectedVersion)
}

func stagedAssetName(assetName string) string {
	if strings.HasSuffix(strings.ToLower(assetName), ".exe") {
		return assetName[:len(assetName)-4] + ".tmp.exe"
	}
	return assetName + ".tmp"
}

func verifyCLIVersionOutput(output, expectedVersion string) error {
	trimmed := strings.TrimSpace(output)
	if expectedVersion == "" {
		if trimmed == "" {
			return errors.New("新版本 EGA-CLI version 输出为空")
		}
		return nil
	}
	firstLine := strings.TrimSpace(strings.SplitN(trimmed, "\n", 2)[0])
	if strings.HasPrefix(firstLine, "EGA ") {
		for _, field := range strings.Fields(firstLine) {
			if field == expectedVersion || field == "v"+expectedVersion {
				return nil
			}
		}
	}
	return fmt.Errorf("新版本 EGA-CLI 输出 %q 与目标版本 %s 不一致", output, expectedVersion)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	return writeBody(in, dst)
}

// writeBody 把响应体写到 destination，失败时不留残文件。
func writeBody(body io.Reader, destination string) error {
	file, err := os.Create(destination)
	if err != nil {
		return err
	}
	_, copyError := io.Copy(file, body)
	closeError := file.Close()
	if copyError != nil {
		_ = os.Remove(destination)
		return copyError
	}
	if closeError != nil {
		_ = os.Remove(destination)
		return closeError
	}
	return nil
}

// replaceExecutable 用 staged 覆盖 current；旧文件若仍被当前进程占用则静默保留为 .old，待下次启动自动清理。
func replaceExecutable(current, staged string) error {
	backup := current + ".old"
	_ = os.Remove(backup)
	if _, err := os.Stat(current); err == nil {
		if err := os.Rename(current, backup); err != nil {
			return fmt.Errorf("无法替换 %s（可能仍在运行）：%w", current, err)
		}
	}
	if err := os.Rename(staged, current); err != nil {
		_ = os.Rename(backup, current)
		return err
	}
	_ = os.Remove(backup)
	return nil
}

// ResolveCLITargetPath 返回当前运行的 ega 可执行文件路径（解析软链接），失败时回退 ~/.ega/cli/ega(.exe)。
func ResolveCLITargetPath() (string, error) {
	if exe, err := os.Executable(); err == nil && exe != "" {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
			return resolved, nil
		}
		return exe, nil
	}
	home, err := EGAHomeDir()
	if err != nil {
		return "", err
	}
	name := "ega"
	if runtime.GOOS == "windows" {
		name = "ega.exe"
	}
	return filepath.Join(home, "cli", name), nil
}

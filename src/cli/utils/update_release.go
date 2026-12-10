package utils

// update_release.go 让 ega update 在合并完成后直接安装官方 Release 的 CLI。
//
// 用户端不需要 Go 工具链和 gh：更新只下载与目标标签对应的发布资产（Windows 为
// ega.exe，Linux 为 ega）。二进制先取公开分发包 Fudan-RobotEGA/ega-forge-studio，
// 匿名即可下载；缺失时退回私有源仓库，依次试 GH_TOKEN / GITHUB_TOKEN、git 已保存
// 的凭据（克隆时用过的登录信息）和 gh CLI 的登录令牌。
// Windows 不允许删除正在运行的镜像但允许改名，所以替换时先把旧文件挪成
// <name>.old，再把新文件放到位。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	// releaseRepository 是私有源仓库：源码、固件和维护者的 Release。
	releaseRepository = "Fudan-RobotEGA/EGA-Forge"
	// distributionRepository 是公开分发包，只放二进制，匿名即可下载。
	distributionRepository = "Fudan-RobotEGA/ega-forge-studio"
	releaseHost            = "github.com"
	minimumCLIAssetSize    = 1 << 20
	releaseDownloadTimeout = 2 * time.Minute
)

// 这些地址在测试里会被替换成本地服务。
var (
	distributionDownloadBase = "https://github.com/" + distributionRepository + "/releases/download"
	distributionPageBase     = "https://github.com/" + distributionRepository + "/releases/tag"
	releaseDownloadBase      = "https://github.com/" + releaseRepository + "/releases/download"
	releaseAPIBase           = "https://api.github.com/repos/" + releaseRepository
	releasePageBase          = "https://github.com/" + releaseRepository + "/releases/tag"
)

// errMissingAsset 表示发布里没有该平台的资产。
var errMissingAsset = errors.New("发布资产不存在")

// cliAssetName 返回该平台的发布资产名；不支持的平台返回 false。
func cliAssetName(goos string) (string, bool) {
	switch goos {
	case "windows":
		return "ega.exe", true
	case "linux":
		return "ega", true
	}
	return "", false
}

// releaseAssetURL 拼出某个标签下资产的匿名下载地址。
func releaseAssetURL(tag, asset string) string {
	return fmt.Sprintf("%s/%s/%s", releaseDownloadBase, tag, asset)
}

// releasePageURL 给出人工下载用的页面地址。
func releasePageURL(tag string) string {
	return fmt.Sprintf("%s/%s", releasePageBase, tag)
}

// distributionAssetURL 拼出公开分发包里某个标签下资产的匿名下载地址。
func distributionAssetURL(tag, asset string) string {
	return fmt.Sprintf("%s/%s/%s", distributionDownloadBase, tag, asset)
}

// distributionPageURL 给出公开分发包的发布页面，人工下载时不需要登录。
func distributionPageURL(tag string) string {
	return fmt.Sprintf("%s/%s", distributionPageBase, tag)
}

// installReleaseCLI 下载 tag 对应的 CLI 并放进仓库根目录。
func installReleaseCLI(root, tag string) error {
	asset, ok := cliAssetName(runtime.GOOS)
	if !ok {
		return fmt.Errorf("当前平台 %s 没有发布资产，请从源码构建", runtime.GOOS)
	}
	return downloadAndInstallCLI(root, tag, asset)
}

// downloadAndInstallCLI 先把资产下载到 build/cli-download，再覆盖根目录同名文件。
// 先落到构建目录是必要的：仓库根目录带低完整性标签时直接在其中写入会被拒绝。
func downloadAndInstallCLI(root, tag, asset string) error {
	stage := filepath.Join(root, "build", "cli-download")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return fmt.Errorf("创建下载目录失败：%w", err)
	}
	staged := filepath.Join(stage, asset)
	_ = os.Remove(staged)
	if err := fetchReleaseAsset(tag, asset, staged); err != nil {
		return err
	}
	return installStagedCLI(root, staged, asset)
}

// fetchReleaseAsset 取回 tag 下的资产：先匿名下载公开分发包，再匿名试私有源仓库，
// 最后才用凭据走私有源仓库的 API。公开分发包不需要任何令牌。
func fetchReleaseAsset(tag, asset, destination string) error {
	anonymous := downloadFile(distributionAssetURL(tag, asset), destination)
	if anonymous == nil {
		return nil
	}
	if err := downloadFile(releaseAssetURL(tag, asset), destination); err == nil {
		return nil
	}
	token := releaseToken()
	if token == "" {
		return fmt.Errorf("%w。可从 %s 下载 %s 放到仓库根目录；需要令牌时设置 GH_TOKEN，或先 gh auth login",
			anonymous, distributionPageURL(tag), asset)
	}
	if err := downloadAssetWithToken(tag, asset, token, destination); err != nil {
		return fmt.Errorf("%w\n令牌可能没有该私有仓库的读取权限：classic PAT 需要 repo 范围，fine-grained 令牌需要 Contents 读取权限", err)
	}
	return nil
}

// releaseToken 依次取环境变量、git 已保存的 GitHub 凭据与 gh CLI 的登录令牌。
func releaseToken() string {
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	for _, discover := range []func() string{gitCredentialTokenStub, ghTokenStub} {
		if value := discover(); value != "" {
			return value
		}
	}
	return ""
}

var (
	// gitCredentialTokenStub 与 ghTokenStub 让测试绕开本机凭据。
	gitCredentialTokenStub = gitCredentialToken
	ghTokenStub            = ghToken
)

// gitCredentialToken 用 git 的凭据助手取 github.com 的令牌，用户克隆过仓库就能用。
// GIT_TERMINAL_PROMPT=0：缺凭据时直接失败，不在终端追问用户名密码——GitHub
// 早已不接受账号密码，追问只会让用户白输一遍。
func gitCredentialToken() string {
	command := exec.Command("git", "credential", "fill")
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	command.Stdin = strings.NewReader("protocol=https\nhost=" + releaseHost + "\n\n")
	output, err := command.Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(output), "\n") {
		if value, found := strings.CutPrefix(line, "password="); found {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// ghToken 取 gh CLI 已登录的令牌；没装 gh 或没登录时返回空串。
func ghToken() string {
	output, err := exec.Command("gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// downloadAssetWithToken 用令牌查询发布信息，再按资产 ID 下载，避免重定向丢凭证。
func downloadAssetWithToken(tag, asset, token, destination string) error {
	client := &http.Client{Timeout: releaseDownloadTimeout}
	request, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/releases/tags/%s", releaseAPIBase, tag), nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("读取 %s 的发布信息失败：%w", tag, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("读取 %s 的发布信息失败：HTTP %d", tag, response.StatusCode)
	}
	var release struct {
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(response.Body).Decode(&release); err != nil {
		return fmt.Errorf("解析 %s 的发布信息失败：%w", tag, err)
	}
	for _, item := range release.Assets {
		if item.Name == asset {
			if err := downloadURLWithToken(client, item.URL, token, destination); err != nil {
				return err
			}
			if err := verifyAssetDigest(destination, item.Digest); err != nil {
				_ = os.Remove(destination)
				return err
			}
			return nil
		}
	}
	return fmt.Errorf("%w：%s", errMissingAsset, asset)
}

// verifyAssetDigest 比对 GitHub API 返回的 SHA-256 摘要。
func verifyAssetDigest(path, digest string) error {
	if digest == "" {
		return nil
	}
	algorithm, expected, ok := strings.Cut(digest, ":")
	if !ok || algorithm != "sha256" {
		return fmt.Errorf("发布资产 SHA-256 摘要格式无效：%s", digest)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	actual := sha256.Sum256(data)
	if hex.EncodeToString(actual[:]) != expected {
		_ = os.Remove(path)
		return fmt.Errorf("发布资产 SHA-256 校验失败：%s", filepath.Base(path))
	}
	return nil
}

// downloadURLWithToken 带令牌下载资产本体（GitHub 资产接口要求 octet-stream）。
func downloadURLWithToken(client *http.Client, url, token, destination string) error {
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/octet-stream")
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

// downloadFile 把 url 的内容写到 destination。
func downloadFile(url, destination string) error {
	client := &http.Client{Timeout: releaseDownloadTimeout}
	response, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("下载 %s 失败：%w", url, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 %s 失败：HTTP %d", url, response.StatusCode)
	}
	return writeBody(response.Body, destination)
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

// installStagedCLI 校验并安装已下载的资产；下到不足 1 MB 的文件视为失败。
func installStagedCLI(root, staged, asset string) error {
	info, err := os.Stat(staged)
	if err != nil {
		return err
	}
	if info.Size() < minimumCLIAssetSize {
		_ = os.Remove(staged)
		return fmt.Errorf("下载到的 %s 只有 %d 字节，不是有效的发布资产", asset, info.Size())
	}
	file, err := os.Open(staged)
	if err != nil {
		return err
	}
	var magic [4]byte
	_, readErr := io.ReadFull(file, magic[:])
	_ = file.Close()
	if readErr != nil || runtime.GOOS == "windows" && (magic[0] != 'M' || magic[1] != 'Z') || runtime.GOOS == "linux" && (magic[0] != 0x7f || magic[1] != 'E' || magic[2] != 'L' || magic[3] != 'F') {
		_ = os.Remove(staged)
		return fmt.Errorf("下载到的 %s 可执行格式与当前平台 %s 不匹配", asset, runtime.GOOS)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(staged, 0o755); err != nil {
			return err
		}
	}
	return replaceExecutable(filepath.Join(root, asset), staged)
}

// replaceExecutable 用 staged 覆盖 current；旧文件无法删除时保留为 .old。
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
	if err := os.Remove(backup); err != nil && !os.IsNotExist(err) {
		fmt.Printf("旧的可执行文件仍被占用，保留为 %s，退出后可以删除。\n", filepath.Base(backup))
	}
	return nil
}

// installCLIAsset 可被测试替换，避免更新流程真的访问网络。
var installCLIAsset = installReleaseCLI

// InstallCLIAfterUpdate 在合并成功后安装新版本 CLI，失败只告警。
func InstallCLIAfterUpdate(root, tag string) {
	if tag == "" {
		if data, err := os.ReadFile(filepath.Join(root, "VERSION")); err == nil {
			tag = "v" + strings.TrimSpace(string(data))
		}
	}
	asset, supported := cliAssetName(runtime.GOOS)
	if tag == "" || !supported {
		fmt.Println("未能确定发布标签，正在运行的仍是旧 CLI；请从 Release 下载后放到仓库根目录。")
		return
	}
	fmt.Printf("正在从 Release 下载 %s 的 %s…\n", tag, asset)
	if err := installCLIAsset(root, tag); err != nil {
		fmt.Fprintf(os.Stderr, "下载 CLI 失败：%v\n请从 %s 下载 %s 放到仓库根目录，或运行 bash _tools/setup.bash --build（Windows：_tools/setup.ps1 -Build）从源码构建。\n",
			err, distributionPageURL(tag), asset)
		return
	}
	fmt.Println("已更新仓库根目录的 CLI，重新运行 ega 即使用新版本；GUI 可从同一 Release 下载 ega-studio.exe。")
}

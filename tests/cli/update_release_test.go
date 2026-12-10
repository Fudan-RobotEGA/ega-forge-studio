package utils

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// stubRelease 把匿名下载地址指向 404，把 API 指向带令牌校验的测试服务。
func stubRelease(t *testing.T, payload []byte) {
	t.Helper()
	const token = "test-token"
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/download/v1.2.3/ega.exe":
			writer.WriteHeader(http.StatusNotFound)
		case "/api/releases/tags/v1.2.3":
			if request.Header.Get("Authorization") != "Bearer "+token {
				writer.WriteHeader(http.StatusUnauthorized)
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			body := fmt.Sprintf(`{"assets":[{"name":"ega.exe","url":"%s/assets/1"}]}`, server.URL)
			_, _ = writer.Write([]byte(body))
		case "/assets/1":
			if request.Header.Get("Authorization") != "Bearer "+token {
				writer.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = writer.Write(payload)
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	savedDownload, savedDistribution, savedAPI := releaseDownloadBase, distributionDownloadBase, releaseAPIBase
	releaseDownloadBase = server.URL + "/download"
	distributionDownloadBase = server.URL + "/download"
	releaseAPIBase = server.URL + "/api"
	t.Cleanup(func() {
		releaseDownloadBase, distributionDownloadBase, releaseAPIBase = savedDownload, savedDistribution, savedAPI
	})
	t.Setenv("GH_TOKEN", token)
}

func TestFetchReleaseAssetFallsBackToTokenAPI(t *testing.T) {
	payload := []byte("release-binary")
	stubRelease(t, payload)
	destination := filepath.Join(t.TempDir(), "ega.exe")
	if err := fetchReleaseAsset("v1.2.3", "ega.exe", destination); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(payload) {
		t.Fatalf("下载内容 = %q", data)
	}
}

func TestFetchReleaseAssetReportsMissingAsset(t *testing.T) {
	stubRelease(t, nil)
	destination := filepath.Join(t.TempDir(), "ega")
	err := fetchReleaseAsset("v1.2.3", "ega", destination)
	if !errors.Is(err, errMissingAsset) {
		t.Fatalf("缺少资产时应返回 errMissingAsset，实际 %v", err)
	}
}

// stubReleaseCredentials 让两个凭据来源都不命中，避免测试碰到本机凭据。
func stubReleaseCredentials(t *testing.T, token string) {
	t.Helper()
	savedGit, savedGH := gitCredentialTokenStub, ghTokenStub
	gitCredentialTokenStub = func() string { return token }
	ghTokenStub = func() string { return token }
	t.Cleanup(func() { gitCredentialTokenStub, ghTokenStub = savedGit, savedGH })
}

func TestFetchReleaseAssetWithoutTokenReportsAnonymousFailure(t *testing.T) {
	stubRelease(t, nil)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	stubReleaseCredentials(t, "")
	destination := filepath.Join(t.TempDir(), "ega.exe")
	err := fetchReleaseAsset("v1.2.3", "ega.exe", destination)
	if err == nil || errors.Is(err, errMissingAsset) {
		t.Fatalf("没有令牌时应报匿名下载失败，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "GH_TOKEN") {
		t.Fatalf("报错应提示 GH_TOKEN，实际 %v", err)
	}
}

func TestFetchReleaseAssetFallsBackToGitCredential(t *testing.T) {
	payload := []byte("release-binary")
	stubRelease(t, payload)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	stubReleaseCredentials(t, "test-token")
	destination := filepath.Join(t.TempDir(), "ega.exe")
	if err := fetchReleaseAsset("v1.2.3", "ega.exe", destination); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(payload) {
		t.Fatalf("下载内容 = %q", data)
	}
}

func TestInstallStagedCLIReplacesBinary(t *testing.T) {
	root := t.TempDir()
	name := "ega.exe"
	if runtime.GOOS != "windows" {
		name = "ega"
	}
	current := filepath.Join(root, name)
	if err := os.WriteFile(current, []byte("old-binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(root, "staged")
	payload := make([]byte, minimumCLIAssetSize+16)
	for index := range payload {
		payload[index] = byte(index)
	}
	if runtime.GOOS == "windows" {
		payload[0], payload[1] = 'M', 'Z'
	} else {
		copy(payload, "\x7fELF")
	}
	if err := os.WriteFile(staged, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installStagedCLI(root, staged, name); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(current)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != len(payload) || data[0] != payload[0] || data[len(data)-1] != payload[len(payload)-1] {
		t.Fatal("根目录可执行文件没有被替换")
	}
	if _, err := os.Stat(current + ".old"); !os.IsNotExist(err) {
		t.Fatal("替换后应删除 .old 备份")
	}
}

func TestInstallStagedCLIRejectsSmallAsset(t *testing.T) {
	root := t.TempDir()
	staged := filepath.Join(root, "staged")
	if err := os.WriteFile(staged, []byte("too small"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installStagedCLI(root, staged, "ega.exe"); err == nil {
		t.Fatal("过小的资产应被拒绝")
	}
}

func TestDownloadFileRejectsErrorStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	destination := filepath.Join(t.TempDir(), "asset")
	if err := downloadFile(server.URL+"/ega.exe", destination); err == nil {
		t.Fatal("404 应返回错误")
	}
	if _, err := os.Stat(destination); !os.IsNotExist(err) {
		t.Fatal("失败时不应留下文件")
	}
}

// TestFetchReleaseAssetLive 真去下载一次发布资产，默认跳过，靠环境变量开启。
func TestFetchReleaseAssetLive(t *testing.T) {
	if os.Getenv("EGA_RELEASE_LIVE_TEST") == "" {
		t.Skip("设置 EGA_RELEASE_LIVE_TEST=1 才会访问真实发布")
	}
	asset, ok := cliAssetName(runtime.GOOS)
	if !ok {
		t.Skip("当前平台没有发布资产")
	}
	destination := filepath.Join(t.TempDir(), asset)
	if err := fetchReleaseAsset("v"+strings.TrimSpace(readVersionFile(t)), asset, destination); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() < minimumCLIAssetSize {
		t.Fatalf("资产只有 %d 字节", info.Size())
	}
	t.Logf("下载 %s：%d 字节", asset, info.Size())
}

// readVersionFile 读取测试工程快照的 VERSION，供可选的实网测试确定标签。
func readVersionFile(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "tests", "data", "project"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

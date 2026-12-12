package commands

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/update"
)

func TestSelfUpdateComponentSelection(t *testing.T) {
	cases := []struct {
		name          string
		current       string
		studioVersion string
		studioExists  bool
		cliOnly       bool
		withStudio    bool
		force         bool
		requested     string
		checkOnly     bool
		want          []string
	}{
		{name: "最新CLI补装Studio", current: "0.4.3", withStudio: true, want: []string{"studio"}},
		{name: "显式重新安装Studio", current: "0.4.3", studioExists: true, studioVersion: "v0.4.3", withStudio: true, want: []string{"studio"}},
		{name: "补齐旧Studio", current: "0.4.3", studioExists: true, studioVersion: "v0.4.2", want: []string{"studio"}},
		{name: "兼容缺少版本记录的安装", current: "0.4.3", studioExists: true, want: []string{"studio"}},
		{name: "整套已是最新", current: "0.4.3", studioExists: true, studioVersion: "v0.4.3"},
		{name: "仅有CLI且已是最新", current: "0.4.3"},
		{name: "较新本地版本保持不变", current: "0.5.0", studioExists: true, studioVersion: "v0.5.0"},
		{name: "仅更新CLI", current: "0.4.2", studioExists: true, studioVersion: "v0.4.2", cliOnly: true, want: []string{"cli"}},
		{name: "CLIOnly保留旧Studio", current: "0.4.3", studioExists: true, studioVersion: "v0.4.2", cliOnly: true},
		{name: "更新整套", current: "0.4.2", studioExists: true, studioVersion: "v0.4.2", want: []string{"cli", "studio"}},
		{name: "强制重新安装", current: "0.4.3", studioExists: true, studioVersion: "v0.4.3", force: true, want: []string{"cli", "studio"}},
		{name: "切换指定版本", current: "0.5.0", studioExists: true, studioVersion: "v0.5.0", requested: "v0.4.3", want: []string{"cli", "studio"}},
		{name: "检查部分更新", current: "0.4.3", studioExists: true, studioVersion: "v0.4.2", checkOnly: true},
		{name: "检查补装", current: "0.4.3", withStudio: true, checkOnly: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			studioDir := filepath.Join(home, "studio")
			versionPath := filepath.Join(studioDir, "VERSION")
			if tc.studioExists {
				writeUpdateTestFile(t, filepath.Join(studioDir, "ega-studio.exe"), "old-studio")
			}
			if tc.studioVersion != "" {
				writeUpdateTestFile(t, versionPath, tc.studioVersion+"\n")
			}
			var installed []string
			fetchCount := 0
			deps := testSelfUpdateDependencies(home, func(opts update.SelfUpdateAssetOptions) error {
				component := "cli"
				if strings.Contains(opts.AssetName, "studio") {
					component = "studio"
				}
				installed = append(installed, component)
				if opts.Tag != "v0.4.3" || opts.ExpectedHash == "" || opts.SmokeVersion != (component == "cli") {
					t.Fatalf("更新参数错误：%+v", opts)
				}
				writeUpdateTestFile(t, opts.TargetPath, "new-"+component)
				return nil
			})
			fetch := deps.fetchChecksums
			deps.fetchChecksums = func(tag string) (map[string]string, error) {
				fetchCount++
				return fetch(tag)
			}
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&out)
			err := runSelfUpdateWithDependencies(cmd, selfUpdateRequest{
				CurrentVersion: tc.current, Requested: tc.requested, CLIOnly: tc.cliOnly,
				WithStudio: tc.withStudio, Force: tc.force, CheckOnly: tc.checkOnly,
			}, deps)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(installed, tc.want) {
				t.Fatalf("安装组件 = %v，期望 %v", installed, tc.want)
			}
			wantFetch := 0
			if len(tc.want) > 0 {
				wantFetch = 1
			}
			if fetchCount != wantFetch {
				t.Fatalf("校验清单请求次数 = %d，期望 %d", fetchCount, wantFetch)
			}
			version, readErr := os.ReadFile(versionPath)
			if slices.Contains(tc.want, "studio") {
				if readErr != nil || string(version) != "v0.4.3\n" {
					t.Fatalf("Studio 版本记录 = %q，错误：%v", version, readErr)
				}
			} else if tc.studioVersion != "" && string(version) != tc.studioVersion+"\n" {
				t.Fatalf("跳过 Studio 时版本记录发生变化：%q", version)
			} else if tc.studioVersion == "" && !os.IsNotExist(readErr) {
				t.Fatalf("跳过 Studio 时意外创建版本记录：%v", readErr)
			}
			if tc.checkOnly && !strings.Contains(out.String(), "有组件需要安装或更新") {
				t.Fatalf("检查结果未提示待完成更新：%s", out.String())
			}
		})
	}
}

func TestSelfUpdateRetryAfterStudioFailure(t *testing.T) {
	home := t.TempDir()
	studioTarget := filepath.Join(home, "studio", "ega-studio.exe")
	versionPath := filepath.Join(home, "studio", "VERSION")
	writeUpdateTestFile(t, studioTarget, "old-studio")
	writeUpdateTestFile(t, versionPath, "v0.4.2\n")
	failStudio := true
	var installed []string
	deps := testSelfUpdateDependencies(home, func(opts update.SelfUpdateAssetOptions) error {
		installed = append(installed, opts.AssetName)
		if strings.Contains(opts.AssetName, "studio") && failStudio {
			return errors.New("模拟文件被占用")
		}
		writeUpdateTestFile(t, opts.TargetPath, "new-binary")
		return nil
	})
	cmd := &cobra.Command{}
	cmd.SetOut(&bytes.Buffer{})
	if err := runSelfUpdateWithDependencies(cmd, selfUpdateRequest{CurrentVersion: "0.4.2"}, deps); err == nil {
		t.Fatal("期望 Studio 更新失败")
	}
	if version, _ := os.ReadFile(versionPath); string(version) != "v0.4.2\n" {
		t.Fatalf("失败后版本记录发生变化：%q", version)
	}
	if data, _ := os.ReadFile(studioTarget); string(data) != "old-studio" {
		t.Fatal("失败后旧 Studio 被覆盖")
	}
	failStudio = false
	if err := runSelfUpdateWithDependencies(cmd, selfUpdateRequest{CurrentVersion: "0.4.3"}, deps); err != nil {
		t.Fatal(err)
	}
	want := []string{"ega-windows-amd64.exe", "ega-studio-windows-amd64.exe", "ega-studio-windows-amd64.exe"}
	if !reflect.DeepEqual(installed, want) {
		t.Fatalf("重试安装顺序 = %v，期望 %v", installed, want)
	}
	if version, _ := os.ReadFile(versionPath); string(version) != "v0.4.3\n" {
		t.Fatalf("重试后版本记录未更新：%q", version)
	}
}

func testSelfUpdateDependencies(home string, install func(update.SelfUpdateAssetOptions) error) selfUpdateDependencies {
	return selfUpdateDependencies{
		goos: "windows", goarch: "amd64",
		resolveTag: func(string) (string, error) { return "v0.4.3", nil },
		homeDir:    func() (string, error) { return home, nil },
		cliTarget:  func() (string, error) { return filepath.Join(home, "cli", "ega.exe"), nil },
		fetchChecksums: func(string) (map[string]string, error) {
			return map[string]string{"ega-windows-amd64.exe": "cli-hash", "ega-studio-windows-amd64.exe": "studio-hash"}, nil
		},
		install: install,
	}
}

func writeUpdateTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

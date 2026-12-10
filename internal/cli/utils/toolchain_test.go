package utils

import (
	"errors"
	"strings"
	"testing"
)

func TestParseToolVersionAndAtLeast(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"cmake", "cmake version 3.28.3\n\nCMake suite maintained...", "3.28.3"},
		{"ninja", "1.12.1\n", "1.12.1"},
		{"arm-none-eabi-gcc", "arm-none-eabi-gcc (Arm GNU Toolchain 13.2.rel1) 13.2.1 20231009", "13.2.1"},
		{"openocd", "Open On-Chip Debugger 0.12.0\nLicensed under GNU GPL v2", "0.12.0"},
		{"git", "git version 2.45.2", "2.45.2"},
	}
	for _, tc := range cases {
		if got := ParseToolVersion(tc.name, tc.raw); got != tc.want {
			t.Fatalf("ParseToolVersion(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}

	if !VersionAtLeast("3.22.0", "3.22.0") {
		t.Fatal("3.22.0 应满足 >= 3.22.0")
	}
	if !VersionAtLeast("3.28", "3.22.0") {
		t.Fatal("3.28 应满足 >= 3.22.0")
	}
	if !VersionAtLeast("4.0.0", "3.22.0") {
		t.Fatal("4.0.0 应满足 >= 3.22.0")
	}
	if VersionAtLeast("3.21.9", "3.22.0") {
		t.Fatal("3.21.9 不应满足 >= 3.22.0")
	}
	if VersionAtLeast("unknown", "3.22.0") {
		t.Fatal("无法解析的版本不应满足要求")
	}
}

func TestInspectToolchainWindowsScoopHints(t *testing.T) {
	probe := toolchainProbe{
		goos:   "windows",
		goarch: "amd64",
		lookPath: func(file string) (string, error) {
			switch file {
			case "cmake":
				return `C:\tools\cmake.exe`, nil
			case "git":
				return `C:\tools\git.exe`, nil
			default:
				return "", errors.New("not found")
			}
		},
		runVersion: func(path string) (string, error) {
			if strings.Contains(path, "cmake") {
				return "cmake version 3.20.1", nil
			}
			return "git version 2.44.0", nil
		},
	}

	report := inspectToolchainWith(probe, toolchainSpecs)
	if report.BuildReady {
		t.Fatal("cmake 版本过低且缺少 ninja/arm-gcc 时 BuildReady 应为 false")
	}
	if report.FlashReady {
		t.Fatal("缺少 openocd 时 FlashReady 应为 false")
	}
	if !report.SyncReady {
		t.Fatal("git 可用时 SyncReady 应为 true")
	}
	if report.Tools[0].State != ToolStateOutdated {
		t.Fatalf("cmake 状态应为 outdated，实际 %s", report.Tools[0].State)
	}
	if len(report.InstallHints) != 2 {
		t.Fatalf("应返回必需与可选两组安装提示，实际 %d 组", len(report.InstallHints))
	}
	buildCmds := strings.Join(report.InstallHints[0].Commands, "\n")
	for _, want := range []string{"irm https://get.scoop.sh | iex", "scoop bucket add extras", "scoop install cmake ninja extras/gcc-arm-none-eabi"} {
		if !strings.Contains(buildCmds, want) {
			t.Fatalf("Windows 构建安装命令缺少 %q：\n%s", want, buildCmds)
		}
	}
	flashCmds := strings.Join(report.InstallHints[1].Commands, "\n")
	if !strings.Contains(flashCmds, "scoop install extras/openocd") {
		t.Fatalf("Windows 可选安装命令应包含 extras/openocd：\n%s", flashCmds)
	}
}

func TestInspectToolchainLinuxAptHints(t *testing.T) {
	probe := toolchainProbe{
		goos:   "linux",
		goarch: "amd64",
		lookPath: func(file string) (string, error) {
			switch file {
			case "apt-get", "cmake", "ninja", "git":
				return "/usr/bin/" + file, nil
			default:
				return "", errors.New("not found")
			}
		},
		runVersion: func(path string) (string, error) {
			switch path {
			case "/usr/bin/cmake":
				return "cmake version 3.28.3", nil
			case "/usr/bin/ninja":
				return "1.11.1", nil
			default:
				return "git version 2.43.0", nil
			}
		},
	}

	report := inspectToolchainWith(probe, toolchainSpecs)
	if report.PackageManager != "apt" {
		t.Fatalf("包管理器应为 apt，实际 %q", report.PackageManager)
	}
	if len(report.InstallHints) != 2 {
		t.Fatalf("应返回两组安装提示，实际 %d", len(report.InstallHints))
	}
	if got := report.InstallHints[0].Commands[0]; got != "sudo apt-get update && sudo apt-get install -y gcc-arm-none-eabi" {
		t.Fatalf("apt 构建安装命令不符：%q", got)
	}
	if got := report.InstallHints[1].Commands[0]; got != "sudo apt-get update && sudo apt-get install -y openocd" {
		t.Fatalf("apt 烧录安装命令不符：%q", got)
	}
}

func TestRequireToolsWith(t *testing.T) {
	probe := toolchainProbe{
		goos:   "darwin",
		goarch: "arm64",
		lookPath: func(file string) (string, error) {
			switch file {
			case "cmake", "ninja", "arm-none-eabi-gcc", "arm-none-eabi-g++", "arm-none-eabi-objcopy", "arm-none-eabi-size":
				return "/opt/homebrew/bin/" + file, nil
			default:
				return "", errors.New("not found")
			}
		},
		runVersion: func(path string) (string, error) {
			if strings.HasSuffix(path, "cmake") {
				return "cmake version 3.29.0", nil
			}
			return "1.0.0", nil
		},
	}

	if err := requireToolsWith(probe, ToolCategoryBuild); err != nil {
		t.Fatalf("构建工具齐全时不应报错: %v", err)
	}
	err := requireToolsWith(probe, ToolCategoryBuild, ToolCategoryFlash)
	if err == nil {
		t.Fatal("缺少 openocd 时 deploy 预检应报错")
	}
	if !strings.Contains(err.Error(), "openocd") || !strings.Contains(err.Error(), "ega doctor") {
		t.Fatalf("报错应指出缺失工具并提示 ega doctor，实际: %v", err)
	}
}

package doctor

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"egaforge/studio/internal/probe"
)

// ToolCategory 表示外部工具所属的使用场景。
type ToolCategory string

const (
	ToolCategoryBuild ToolCategory = "build"
	ToolCategoryFlash ToolCategory = "flash"
	ToolCategorySync  ToolCategory = "sync"
)

// ToolState 表示单个外部工具的检查状态。
type ToolState string

const (
	ToolStateOK       ToolState = "ok"
	ToolStateMissing  ToolState = "missing"
	ToolStateOutdated ToolState = "outdated"
)

// ToolSpec 描述一个需要检查的外部工具。
type ToolSpec struct {
	Name       string
	Label      string
	Category   ToolCategory
	Required   bool
	MinVersion string
}

// ToolCheck 保存单个外部工具的检查结果。
type ToolCheck struct {
	Name       string       `json:"name"`
	Label      string       `json:"label"`
	Category   ToolCategory `json:"category"`
	Required   bool         `json:"required"`
	MinVersion string       `json:"minVersion,omitempty"`
	State      ToolState    `json:"state"`
	Version    string       `json:"version,omitempty"`
	Path       string       `json:"path,omitempty"`
}

// InstallHint 表示面向某个包管理器的一组安装命令建议。
type InstallHint struct {
	Scope    string   `json:"scope"`
	Commands []string `json:"commands"`
}

// ToolchainReport 汇总本机外部工具链检查结果与安装建议。
type ToolchainReport struct {
	OS             string        `json:"os"`
	Arch           string        `json:"arch"`
	PackageManager string        `json:"packageManager,omitempty"`
	Tools          []ToolCheck   `json:"tools"`
	BuildReady     bool          `json:"buildReady"`
	FlashReady     bool          `json:"flashReady"`
	SyncReady      bool          `json:"syncReady"`
	InstallHints   []InstallHint `json:"installHints,omitempty"`
}

// toolchainSpecs 与固件仓库 CMakeLists.txt / _cmake/gcc-arm-none-eabi.cmake / CMakePresets.json 保持一致。
var toolchainSpecs = []ToolSpec{
	{Name: "cmake", Label: "CMake", Category: ToolCategoryBuild, Required: true, MinVersion: "3.22.0"},
	{Name: "ninja", Label: "Ninja", Category: ToolCategoryBuild, Required: true},
	{Name: "arm-none-eabi-gcc", Label: "ARM GCC", Category: ToolCategoryBuild, Required: true},
	{Name: "arm-none-eabi-g++", Label: "ARM G++", Category: ToolCategoryBuild, Required: true},
	{Name: "arm-none-eabi-objcopy", Label: "ARM objcopy", Category: ToolCategoryBuild, Required: true},
	{Name: "arm-none-eabi-size", Label: "ARM size", Category: ToolCategoryBuild, Required: true},
	{Name: "openocd", Label: "OpenOCD", Category: ToolCategoryFlash, Required: false},
	{Name: "git", Label: "Git", Category: ToolCategorySync, Required: false},
}

type toolchainProbe struct {
	goos       string
	goarch     string
	lookPath   func(file string) (string, error)
	runVersion func(path string) (string, error)
}

func defaultToolchainProbe() toolchainProbe {
	return toolchainProbe{
		goos:       runtime.GOOS,
		goarch:     runtime.GOARCH,
		lookPath:   exec.LookPath,
		runVersion: probeToolVersionOutput,
	}
}

func probeToolVersionOutput(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	command := probe.Command(ctx, path, "--version")
	output, err := command.CombinedOutput()
	text := strings.TrimSpace(string(output))
	if text == "" && err != nil {
		return "", err
	}
	return text, nil
}

// InspectToolchain 检查本机固件构建、烧录与同步所需的全部外部工具。
func InspectToolchain() ToolchainReport {
	return inspectToolchainWith(defaultToolchainProbe(), toolchainSpecs)
}

// RequireTools 在执行依赖外部工具的命令前做定向预检。
func RequireTools(categories ...ToolCategory) error {
	return requireToolsWith(defaultToolchainProbe(), categories...)
}

func requireToolsWith(probe toolchainProbe, categories ...ToolCategory) error {
	wanted := make(map[ToolCategory]bool, len(categories))
	for _, category := range categories {
		wanted[category] = true
	}
	specs := make([]ToolSpec, 0, len(toolchainSpecs))
	for _, spec := range toolchainSpecs {
		if wanted[spec.Category] {
			specs = append(specs, spec)
		}
	}
	report := inspectToolchainWith(probe, specs)
	problems := make([]string, 0, len(report.Tools))
	for _, item := range report.Tools {
		switch item.State {
		case ToolStateMissing:
			problems = append(problems, item.Name+"（缺失）")
		case ToolStateOutdated:
			problems = append(problems, fmt.Sprintf("%s（当前 %s，需要 >= %s）", item.Name, item.Version, item.MinVersion))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("缺少必需外部工具或版本过低：%s。请运行 `ega doctor` 查看检查详情与安装命令", strings.Join(problems, "、"))
}

func inspectToolchainWith(probe toolchainProbe, specs []ToolSpec) ToolchainReport {
	report := ToolchainReport{
		OS:             probe.goos,
		Arch:           probe.goarch,
		PackageManager: detectPackageManager(probe.goos, probe.lookPath),
		Tools:          make([]ToolCheck, 0, len(specs)),
		BuildReady:     true,
		FlashReady:     true,
		SyncReady:      true,
	}

	for _, spec := range specs {
		item := ToolCheck{
			Name:       spec.Name,
			Label:      spec.Label,
			Category:   spec.Category,
			Required:   spec.Required,
			MinVersion: spec.MinVersion,
			State:      ToolStateMissing,
		}
		if path, err := probe.lookPath(spec.Name); err == nil {
			item.Path = path
			item.State = ToolStateOK
			if raw, verErr := probe.runVersion(path); verErr == nil {
				item.Version = ParseToolVersion(raw)
			}
			if spec.MinVersion != "" && (item.Version == "" || !VersionAtLeast(item.Version, spec.MinVersion)) {
				item.State = ToolStateOutdated
			}
		}

		if item.State != ToolStateOK {
			switch spec.Category {
			case ToolCategoryBuild:
				report.BuildReady = false
			case ToolCategoryFlash:
				report.FlashReady = false
			case ToolCategorySync:
				report.SyncReady = false
			}
		}
		report.Tools = append(report.Tools, item)
	}

	report.InstallHints = buildInstallHints(report.OS, report.PackageManager, report.Tools)
	return report
}

var (
	semver3Pattern = regexp.MustCompile(`\b(\d+\.\d+\.\d+)\b`)
	semver2Pattern = regexp.MustCompile(`\b(\d+\.\d+)\b`)
)

// ParseToolVersion 从工具的 --version 输出首行提取版本号。
func ParseToolVersion(raw string) string {
	firstLine := strings.TrimSpace(strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")[0])
	if firstLine == "" {
		return ""
	}
	if match := semver3Pattern.FindStringSubmatch(firstLine); match != nil {
		return match[1]
	}
	if match := semver2Pattern.FindStringSubmatch(firstLine); match != nil {
		return match[1]
	}
	return firstLine
}

// VersionAtLeast 比较点分数字版本，actual >= minimum 时返回 true。
func VersionAtLeast(actual, minimum string) bool {
	left := parseVersionParts(actual)
	right := parseVersionParts(minimum)
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	limit := max(len(left), len(right))
	for i := 0; i < limit; i++ {
		lv, rv := 0, 0
		if i < len(left) {
			lv = left[i]
		}
		if i < len(right) {
			rv = right[i]
		}
		if lv > rv {
			return true
		}
		if lv < rv {
			return false
		}
	}
	return true
}

func parseVersionParts(value string) []int {
	match := semver3Pattern.FindStringSubmatch(value)
	if match == nil {
		match = semver2Pattern.FindStringSubmatch(value)
	}
	if match == nil {
		return nil
	}
	segments := strings.Split(match[1], ".")
	parts := make([]int, 0, len(segments))
	for _, segment := range segments {
		n, err := strconv.Atoi(segment)
		if err != nil {
			return nil
		}
		parts = append(parts, n)
	}
	return parts
}

func detectPackageManager(goos string, lookPath func(string) (string, error)) string {
	has := func(name string) bool {
		_, err := lookPath(name)
		return err == nil
	}
	switch goos {
	case "windows":
		if has("scoop") {
			return "scoop"
		}
		return ""
	case "darwin":
		if has("brew") {
			return "brew"
		}
		return ""
	default:
		for _, candidate := range []struct {
			bin  string
			name string
		}{
			{"apt-get", "apt"},
			{"dnf", "dnf"},
			{"pacman", "pacman"},
			{"zypper", "zypper"},
			{"brew", "brew"},
		} {
			if has(candidate.bin) {
				return candidate.name
			}
		}
		return ""
	}
}

func buildInstallHints(goos, manager string, tools []ToolCheck) []InstallHint {
	missingBuild := make([]ToolCheck, 0, len(tools))
	missingOptional := make([]ToolCheck, 0, len(tools))
	for _, item := range tools {
		if item.State == ToolStateOK {
			continue
		}
		if item.Required {
			missingBuild = append(missingBuild, item)
		} else {
			missingOptional = append(missingOptional, item)
		}
	}

	hints := make([]InstallHint, 0, 2)
	if len(missingBuild) > 0 {
		hints = append(hints, InstallHint{
			Scope:    "固件构建必需工具",
			Commands: installCommandsFor(goos, manager, missingBuild),
		})
	}
	if len(missingOptional) > 0 {
		hints = append(hints, InstallHint{
			Scope:    "可选工具（烧录 / 同步）",
			Commands: installCommandsFor(goos, manager, missingOptional),
		})
	}
	return hints
}

func installCommandsFor(goos, manager string, items []ToolCheck) []string {
	effectiveManager := manager
	if effectiveManager == "" {
		switch goos {
		case "windows":
			effectiveManager = "scoop"
		case "darwin":
			effectiveManager = "brew"
		}
	}

	packages := mapPackages(effectiveManager, items)
	if len(packages) == 0 {
		return []string{"请通过系统包管理器或官方安装包手动安装上述缺失工具并加入 PATH"}
	}

	switch effectiveManager {
	case "scoop":
		commands := make([]string, 0, 3)
		if manager == "" {
			commands = append(commands, "irm https://get.scoop.sh | iex")
		}
		needsExtras := false
		for _, pkg := range packages {
			if strings.HasPrefix(pkg, "extras/") {
				needsExtras = true
				break
			}
		}
		if needsExtras {
			commands = append(commands, "scoop bucket add extras")
		}
		commands = append(commands, "scoop install "+strings.Join(packages, " "))
		return commands
	case "brew":
		commands := make([]string, 0, 2)
		if manager == "" {
			commands = append(commands, "# 请先安装 Homebrew (https://brew.sh)，再执行：")
		}
		commands = append(commands, "brew install "+strings.Join(packages, " "))
		return commands
	case "apt":
		return []string{"sudo apt-get update && sudo apt-get install -y " + strings.Join(packages, " ")}
	case "dnf":
		return []string{"sudo dnf install -y " + strings.Join(packages, " ")}
	case "pacman":
		return []string{"sudo pacman -S --needed " + strings.Join(packages, " ")}
	case "zypper":
		return []string{"sudo zypper install " + strings.Join(packages, " ")}
	default:
		return []string{"请通过系统包管理器安装：" + strings.Join(packages, " ")}
	}
}

func mapPackages(manager string, items []ToolCheck) []string {
	seen := make(map[string]bool, len(items))
	packages := make([]string, 0, len(items))
	add := func(names ...string) {
		for _, name := range names {
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			packages = append(packages, name)
		}
	}

	for _, item := range items {
		switch item.Name {
		case "cmake":
			add("cmake")
		case "ninja":
			switch manager {
			case "apt", "dnf":
				add("ninja-build")
			default:
				add("ninja")
			}
		case "arm-none-eabi-gcc", "arm-none-eabi-g++", "arm-none-eabi-objcopy", "arm-none-eabi-size":
			switch manager {
			case "scoop":
				add("extras/gcc-arm-none-eabi")
			case "apt":
				add("gcc-arm-none-eabi")
			case "dnf", "zypper":
				add("arm-none-eabi-gcc-cs", "arm-none-eabi-gcc-cs-c++")
			case "pacman", "brew":
				add("arm-none-eabi-gcc")
			default:
				add("arm-none-eabi-gcc")
			}
		case "openocd":
			if manager == "scoop" {
				add("extras/openocd")
			} else {
				add("openocd")
			}
		case "git":
			add("git")
		}
	}
	return packages
}

// ToolCategoryLabel 返回工具分组的中文标签。
func ToolCategoryLabel(category ToolCategory) string {
	switch category {
	case ToolCategoryBuild:
		return "固件构建"
	case ToolCategoryFlash:
		return "固件烧录（可选）"
	case ToolCategorySync:
		return "工程同步（可选）"
	default:
		return string(category)
	}
}

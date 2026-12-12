// Package doctor 提供只读的本地诊断。工程检查与可选的工具链、Git 探测分开执行。
package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/cmake"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/migrate"
)

type Status string

const (
	OK    Status = "OK"
	Warn  Status = "WARN"
	Error Status = "ERROR"
	Skip  Status = "SKIP"
)

type Check struct {
	ID      string `json:"id"`
	Group   string `json:"group"`
	Status  Status `json:"status"`
	Target  string `json:"target,omitempty"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

type Report struct {
	Root            string   `json:"root,omitempty"`
	Name            string   `json:"name,omitempty"`
	Type            string   `json:"type,omitempty"`
	Version         string   `json:"version,omitempty"`
	ManifestVersion int      `json:"manifestVersion,omitempty"`
	MinCLI          string   `json:"minCLI,omitempty"`
	Default         string   `json:"defaultTarget,omitempty"`
	Targets         []string `json:"targets,omitempty"`
	Checks          []Check  `json:"checks"`

	// 保留本次检查已有的明细供文本报告展开，避免重复读取工程或改变 JSON 协议。
	MCU              string                  `json:"-"`
	Upstream         string                  `json:"-"`
	InspectedTargets []config.TargetManifest `json:"-"`
	Sync             config.SyncManifest     `json:"-"`
	MatchedFiles     map[string][]string     `json:"-"`
}

// Root 显式指定根目录；留空时从 Start（默认工作目录）逐级向上查找。
type Options struct {
	Root, Start, CLIVersion, Target string
	AllTargets, Required            bool
}

func (r *Report) add(group string, status Status, id, target, path, message, hint string) {
	r.Checks = append(r.Checks, Check{ID: id, Group: group, Status: status, Target: target, Path: path, Message: message, Hint: hint})
}

// 普通命令只认清单；诊断还要识别清单被删掉或损坏的工程。
func discover(o Options) (string, error) {
	start := o.Start
	if o.Root != "" {
		start = o.Root
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return dir, err
	}
	if !info.IsDir() {
		return dir, fmt.Errorf("工程路径应为目录：%s", dir)
	}
	if o.Root != "" {
		return dir, nil
	}
	for {
		if _, err := os.Lstat(config.ManifestPath(dir)); !os.IsNotExist(err) {
			return dir, nil
		}
		if isDir(filepath.Join(dir, "_egadapter")) && isDir(filepath.Join(dir, "_cmake")) && isFile(filepath.Join(dir, "CMakeLists.txt")) {
			return dir, nil
		}
		if migrate.IsLegacyProject(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

func isDir(file string) bool {
	info, err := os.Stat(file)
	return err == nil && info.IsDir()
}

func isFile(file string) bool {
	info, err := os.Stat(file)
	return err == nil && info.Mode().IsRegular()
}

// Inspect 只在前置条件缺失时跳过相应分支。普通目录自动模式返回 nil。
func Inspect(o Options) *Report {
	root, err := discover(o)
	r := &Report{Root: root}
	if err != nil || root == "" {
		if err == nil && !o.Required && o.Target == "" && !o.AllTargets {
			return nil
		}
		msg := "未检测到 EGA-Forge 工程"
		if err != nil {
			msg = err.Error()
		}
		r.add("manifest", Error, "project.not_found", "", root, msg, "使用 --root 指定工程根目录")
		return r
	}
	if migrate.IsLegacyProject(root) {
		ver := migrate.ReadLegacyVersion(root)
		msg := "检测到旧版 EGA-Forge 工程（缺少 egaproject.toml），尚未迁移到新版结构"
		if ver != "" {
			msg = fmt.Sprintf("检测到旧版 EGA-Forge 工程（%s，缺少 egaproject.toml），尚未迁移到新版结构", ver)
		}
		r.add("manifest", Error, "project.legacy", "", root, msg, "运行 ega migrate --dry-run 预览迁移，确认后执行 ega migrate")
		for _, group := range []string{"targets", "config", "code", "sync"} {
			r.add(group, Skip, group+".skipped", "", "", "旧版工程尚未迁移", "")
		}
		return r
	}
	var m *config.Manifest
	if err = config.CheckProjectPath(root, config.ManifestFileName); err == nil {
		m, err = config.LoadManifest(root)
	}
	if err != nil {
		id := "manifest.invalid"
		if _, statErr := os.Stat(config.ManifestPath(root)); os.IsNotExist(statErr) {
			id = "manifest.missing"
		}
		r.add("manifest", Error, id, "", config.ManifestFileName, err.Error(), "检查或从版本库恢复工程清单")
	} else {
		r.Sync, r.MCU, r.Upstream = m.Sync, m.Project.MCU, m.UpstreamURL()
		r.Name, r.Type, r.Version = m.Project.Name, m.Project.Type, m.Forge.Version
		r.ManifestVersion, r.MinCLI, r.Default, r.Targets = m.ManifestVersion, m.Forge.MinCLI, m.Targets.Default, m.TargetNames()
		r.add("manifest", OK, "manifest.valid", "", config.ManifestFileName, fmt.Sprintf("默认目标 %s，声明目标：%s", r.Default, strings.Join(r.Targets, "、")), "")
		if o.CLIVersion == "" {
			r.add("manifest", Skip, "manifest.cli_unknown", "", "forge.min_cli", "未获取到 CLI 版本，工程要求 >= "+r.MinCLI, "检查 PATH 中的 ega")
		} else if err := m.CheckMinCLIVersion(o.CLIVersion); err != nil {
			r.add("manifest", Error, "manifest.cli_too_old", "", "forge.min_cli", err.Error(), "ega update")
		} else {
			r.add("manifest", OK, "manifest.cli", "", "forge.min_cli", fmt.Sprintf("项目要求 %s，当前 CLI %s", r.MinCLI, o.CLIVersion), "")
		}
	}
	r.layout(m)
	presets, err := cmake.Load(root)
	if err != nil {
		r.add("layout", Error, "layout.presets_invalid", "", "CMakePresets.json", err.Error(), "检查项目及用户预设文件")
	}
	if m == nil {
		for _, group := range []string{"targets", "config", "code", "sync"} {
			r.add(group, Skip, group+".skipped", "", "", "工程清单不可用", "")
		}
		return r
	}
	selected := o.Target
	if selected == "" {
		selected = m.Targets.Default
	}
	if _, err := m.Target(selected); err != nil {
		r.add("targets", Error, "target.unknown", selected, "targets", err.Error(), "检查 --target")
	}
	for _, t := range r.checkTargets(m, presets) {
		if o.AllTargets || t.Name == selected {
			r.InspectedTargets = append(r.InspectedTargets, t.TargetManifest)
			r.configuration(m, t)
		}
	}
	r.syncRules(m.Sync)
	return r
}

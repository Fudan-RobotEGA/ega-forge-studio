package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/doctor"
	"egaforge/studio/internal/update"
)

// 仅从已打开或用户上一次明确选择的目录读取，不允许前端指定任意路径。
func (a *App) diagnosticRoot(failed bool) (string, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if !failed {
		return a.root, nil
	}
	if a.failedRoot == "" {
		return "", errors.New("目标目录已变更，请重新选择工程")
	}
	return a.failedRoot, nil
}

type DiagnosticReport struct {
	Root          string               `json:"root"`
	Name          string               `json:"name"`
	Type          string               `json:"type"`
	MCU           string               `json:"mcu"`
	DefaultTarget string               `json:"defaultTarget"`
	Targets       []string             `json:"targets"`
	MinCLI        string               `json:"minCli"`
	ForgeVersion  string               `json:"forgeVersion"`
	Upstream      string               `json:"upstream"`
	Managed       []string             `json:"managed"`
	Exclude       []string             `json:"exclude"`
	Git           *doctor.Worktree     `json:"git"`
	Platform      string               `json:"platform"`
	CLIPath       string               `json:"cliPath"`
	CLIVersion    string               `json:"cliVersion"`
	StudioPath    string               `json:"studioPath"`
	StudioVersion string               `json:"studioVersion"`
	Checks        []doctor.Check       `json:"checks"`
	Hints         []doctor.InstallHint `json:"hints"`
	CheckedAt     int64                `json:"checkedAt"`
}

// Diagnose 是离线快照。仅获取目录时持锁，探测工具和遍历文件期间不占用会话锁。
func (a *App) Diagnose(failed bool) (DiagnosticReport, error) {
	root, err := a.diagnosticRoot(failed)
	if err != nil {
		return DiagnosticReport{}, err
	}
	cli, version := doctor.InspectCLI("")
	report := inspectLocal(root, cli, version, doctor.InspectToolchain())
	if root != "" && report.Name != "" {
		report.Git = doctor.InspectWorktree(root, config.SyncManifest{Managed: report.Managed, Exclude: report.Exclude})
		if report.Type == config.ProjectTypeRobot && report.Git != nil && len(report.Git.Managed) > 0 {
			report.Checks = append(report.Checks, doctor.Check{
				ID: "sync.modified", Group: "sync", Status: doctor.Warn,
				Message: fmt.Sprintf("%d 个同步范围内的文件有本地修改", len(report.Git.Managed)),
				Hint:    "同步前建议先提交或备份这些修改。",
			})
		}
	}
	report.CheckedAt = time.Now().UnixMilli()
	return report, nil
}

func inspectLocal(root string, cli doctor.Check, version string, tools doctor.ToolchainReport) DiagnosticReport {
	exe, _ := os.Executable()
	d := DiagnosticReport{
		Root: root, Platform: tools.OS + "/" + tools.Arch,
		CLIPath: cli.Path, CLIVersion: version, StudioPath: exe, StudioVersion: Version,
		Checks: []doctor.Check{cli}, Hints: tools.InstallHints,
	}
	for _, tool := range tools.Tools {
		c := doctor.Check{ID: "tool." + tool.Name, Group: "environment", Status: doctor.OK, Path: tool.Path, Message: strings.TrimSpace(tool.Label + " " + tool.Version)}
		if tool.State != doctor.ToolStateOK {
			c.Status = doctor.Warn
			if tool.Required {
				c.Status = doctor.Error
			}
			if tool.State == doctor.ToolStateOutdated {
				c.Message += " · 需要 >= " + tool.MinVersion
			} else {
				c.Message += " · 未找到"
			}
			c.Hint = doctor.ToolCategoryLabel(tool.Category) + "：请检查安装路径与 PATH，或参考下方安装指引"
		}
		d.Checks = append(d.Checks, c)
	}
	if root == "" {
		return d
	}
	r := doctor.Inspect(doctor.Options{Root: root, CLIVersion: version, AllTargets: true, Required: true})
	d.Name, d.Type, d.MCU, d.DefaultTarget, d.Targets = r.Name, r.Type, r.MCU, r.Default, r.Targets
	d.MinCLI, d.ForgeVersion = r.MinCLI, r.Version
	d.Managed, d.Exclude = r.Sync.Managed, r.Sync.Exclude
	d.Upstream, _ = publicUpstream(r.Upstream)
	d.Checks = append(d.Checks, r.Checks...)
	if cmp, ok := config.CompareSemVerStrings(Version, r.MinCLI); ok && cmp < 0 {
		d.Checks = append(d.Checks, doctor.Check{
			ID: "manifest.studio_too_old", Group: "manifest", Status: doctor.Error,
			Path: "forge.min_cli", Message: "当前 Studio 版本低于工程要求 " + r.MinCLI,
			Hint: "请关闭 Studio 后运行 ega update --studio",
		})
	}
	return d
}

// 自动联网仅使用无凭据的 HTTPS 上游，避免在界面、导出文件或缓存中泄漏凭据。
func publicUpstream(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false
	}
	return raw, true
}

type VersionReport struct {
	Root     string       `json:"root"`
	Upstream string       `json:"upstream"`
	Tools    update.Entry `json:"tools"`
	Forge    update.Entry `json:"forge"`
	Disabled bool         `json:"disabled"`
}

// CheckVersions 与本地诊断分离。显式检查可越过自动检查开关和过期时间。
func (a *App) CheckVersions(failed, force bool) (VersionReport, error) {
	root, err := a.diagnosticRoot(failed)
	if err != nil {
		return VersionReport{}, err
	}
	a.versionMu.Lock()
	defer a.versionMu.Unlock()
	result := VersionReport{Root: root, Disabled: !force && os.Getenv("EGA_NO_UPDATE_CHECK") == "1"}
	if root != "" && config.CheckProjectPath(root, config.ManifestFileName) == nil {
		if m, err := config.LoadManifest(root); err == nil {
			result.Upstream, _ = publicUpstream(m.UpstreamURL())
		}
	}
	var state update.State
	if result.Disabled {
		file, _ := update.CacheFile("")
		state = update.Read(file)
	} else {
		state = update.Check(update.Request{CheckCLI: true, ForgeUpstream: result.Upstream, Force: force})
	}
	result.Tools, result.Forge = state.CLI, state.Forge[result.Upstream]
	return result, nil
}

// OpenDiagnosticPath 只接受两个固定目的地；目录不存在时避免把路径交给系统执行。
func (a *App) OpenDiagnosticPath(failed, manifest bool) error {
	root, err := a.diagnosticRoot(failed)
	if err != nil {
		return err
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return errors.New("工程目录不可用")
	}
	path := root
	if manifest {
		if err := config.CheckProjectPath(root, config.ManifestFileName); err != nil {
			return err
		}
		path = filepath.Join(root, config.ManifestFileName)
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			return errors.New("未找到有效的 egaproject.toml")
		}
	}
	return openLocalPath(path)
}

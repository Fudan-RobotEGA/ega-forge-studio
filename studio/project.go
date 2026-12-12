package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/migrate"
)

// TargetInfo 中的路径均相对于工程根目录，前端只需传回目标名。
type TargetInfo struct {
	Name         string `json:"name"`
	Variant      string `json:"variant"`
	Config       string `json:"config"`
	GeneratedDir string `json:"generatedDir"`
	Preset       string `json:"preset"`
	DebugPreset  string `json:"debugPreset"`
}

type ProjectInfo struct {
	Root               string       `json:"root"`
	Name               string       `json:"name"`
	Type               string       `json:"type"`
	MCU                string       `json:"mcu"`
	ForgeVersion       string       `json:"forgeVersion"`
	StudioVersion      string       `json:"studioVersion"`
	ManifestVersion    int          `json:"manifestVersion"`
	MinCLI             string       `json:"minCli"`
	DefaultTarget      string       `json:"defaultTarget"`
	EditTarget         string       `json:"editTarget"`
	DebugTarget        string       `json:"debugTarget"`
	Targets            []TargetInfo `json:"targets"`
	LoadError          string       `json:"loadError"`
	SchemaVersion      int64        `json:"schemaVersion"`
	ConfiguredPort     string       `json:"configuredPort"`
	ConfiguredBaudrate int          `json:"configuredBaudrate"`
}

// 显式路径必须就是根目录，避免误打开其上层的另一个工程。
func locateProject(root string) (string, error) {
	source := "--root"
	if root == "" {
		root, source = strings.TrimSpace(os.Getenv("EGA_ROOT")), "EGA_ROOT"
	}
	if root != "" {
		full, err := filepath.Abs(root)
		if err != nil {
			return "", fmt.Errorf("%s 路径无效：%w", source, err)
		}
		if stat, err := os.Stat(full); err != nil || !stat.IsDir() {
			return full, fmt.Errorf("%s 指定的工程目录不存在或不可访问：%s", source, full)
		}
		return full, nil
	}
	if wd, err := os.Getwd(); err == nil {
		if root, err := config.FindProjectRoot(wd); err == nil {
			return root, nil
		}
		if root, ok := migrate.FindLegacyRoot(wd); ok {
			return root, errors.New("检测到旧版 EGA-Forge 工程，请查看诊断中的迁移指引")
		}
	}
	if exe, err := os.Executable(); err == nil {
		if root, err := config.FindProjectRoot(filepath.Dir(exe)); err == nil {
			return root, nil
		}
	}
	return "", errors.New("未找到 egaproject.toml，请打开 EGA-Forge 工程目录")
}

func studioManifest(root string) (*config.Manifest, error) {
	if root == "" {
		return nil, errors.New("请先打开工程")
	}
	if err := config.CheckProjectPath(root, config.ManifestFileName); err != nil {
		return nil, err
	}
	m, err := config.LoadManifest(root)
	if err != nil {
		return nil, err
	}
	if err := m.CheckMinCLIVersion(Version); err != nil {
		return nil, fmt.Errorf("请升级 EGA-Studio，当前版本不满足工程要求：%w", err)
	}
	return m, nil
}

func loadTarget(m *config.Manifest, name string) (*config.Config, error) {
	item, err := m.Target(name)
	if err != nil {
		return nil, err
	}
	if err := config.CheckConfigFile(m.Root, item.Config); err != nil {
		return nil, fmt.Errorf("目标 %s 的配置 %s 不可用：%w", name, item.Config, err)
	}
	return config.LoadFromManifest(m, name)
}

// 每次打开、重载或切换编辑目标都让之前的编辑快照失效，即使 YAML 内容一样。
func (a *App) editMapping() string {
	return strconv.FormatUint(a.editEpoch, 10) + ":" + a.editTarget
}

func sameMapping(old, next config.TargetManifest) bool {
	return old.Name == next.Name && old.Config == next.Config &&
		old.GeneratedDir == next.GeneratedDir && old.ResolvedVariant() == next.ResolvedVariant()
}

func (a *App) currentManifest(target string) (*config.Manifest, error) {
	if a.manifest == nil {
		return nil, errors.New("请先打开有效工程")
	}
	m, err := studioManifest(a.root)
	if err != nil {
		return nil, err
	}
	item, err := m.Target(target)
	if err != nil {
		return nil, err
	}
	if !sameMapping(a.manifest.Targets.Items[target], item) {
		return nil, fmt.Errorf("目标 %s 的清单映射已改变，请重新加载工程", target)
	}
	return m, nil
}

func (a *App) editorManifest(target string) (*config.Manifest, error) {
	if target == "" || target != a.editTarget {
		return nil, errors.New("编辑目标已改变，请重新加载配置")
	}
	m, err := a.currentManifest(target)
	if err != nil {
		return nil, err
	}
	if err := config.CheckConfigFile(m.Root, m.Targets.Items[target].Config); err != nil {
		return nil, fmt.Errorf("目标 %s 的配置不可用：%w", target, err)
	}
	return m, nil
}

func (a *App) Project() ProjectInfo {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	return a.projectInfo()
}

func (a *App) projectInfo() ProjectInfo {
	info := ProjectInfo{
		Root: a.root, StudioVersion: Version, EditTarget: a.editTarget,
		LoadError: a.loadError, ConfiguredBaudrate: 115200, Targets: []TargetInfo{},
	}
	if m := a.manifest; m != nil {
		info.Name, info.Type, info.MCU = m.Project.Name, m.Project.Type, m.Project.MCU
		info.ForgeVersion, info.MinCLI = m.Forge.Version, m.Forge.MinCLI
		info.ManifestVersion, info.DefaultTarget = m.ManifestVersion, m.Targets.Default
		for _, name := range m.TargetNames() {
			t := m.Targets.Items[name]
			info.Targets = append(info.Targets, TargetInfo{
				Name: name, Variant: t.ResolvedVariant(), Config: t.Config, GeneratedDir: t.GeneratedDir,
				Preset: t.Preset, DebugPreset: t.DebugPreset,
			})
		}
	}
	cfg := a.editConfig
	if a.config != nil {
		cfg = a.config
		info.DebugTarget = cfg.Target
	}
	if cfg == nil {
		return info
	}
	schema, _ := cfg.Values.Get("schema_version")
	info.SchemaVersion = projectInteger(schema, 0)
	host := cfg.Host()
	port, _ := host.Get("port")
	info.ConfiguredPort, _ = port.(string)
	baud, _ := host.Get("baudrate")
	info.ConfiguredBaudrate = int(projectInteger(baud, 115200))
	return info
}

func projectInteger(v any, fallback int64) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case float64:
		return int64(n)
	}
	return fallback
}

// OpenProject 取消选择时返回 nil，不改变当前工程和连接。
func (a *App) OpenProject() (*ProjectInfo, error) {
	if a.ctx == nil {
		return nil, errors.New("应用尚未初始化")
	}
	root, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "打开 EGA-Forge 工程"})
	if err != nil || root == "" {
		return nil, err
	}
	info, err := a.openProject(root)
	if err != nil {
		return nil, err
	}
	return &info, nil
}

func (a *App) openProject(root string) (ProjectInfo, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	info, err := a.loadProjectLocked(root, false)
	if err != nil {
		a.failedRoot = root
	}
	return info, err
}

func (a *App) Reload() (ProjectInfo, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	root := a.root
	if root == "" {
		var err error
		root, err = locateProject(a.launchRoot)
		if err != nil {
			return ProjectInfo{}, err
		}
	}
	return a.loadProjectLocked(root, a.manifest != nil)
}

// 先在局部变量中解析候选工程。只有启动时没有可用目标，才接受部分加载结果。
func (a *App) loadProjectLocked(root string, reload bool) (ProjectInfo, error) {
	m, err := studioManifest(root)
	if err != nil {
		return ProjectInfo{}, err
	}
	edit := m.Targets.Default
	if _, ok := m.Targets.Items[a.editTarget]; reload && ok {
		edit = a.editTarget
	}
	editCfg, err := loadTarget(m, edit)
	var loadError string
	if err != nil {
		if a.editConfig != nil || a.config != nil {
			return ProjectInfo{}, err
		}
		loadError = err.Error()
	}

	var debug *config.Config
	if reload && a.config != nil {
		name := a.config.Target
		if t, ok := m.Targets.Items[name]; ok && t.ResolvedVariant() == config.VariantCompetition {
			debug = editCfg
			if name != edit {
				debug, err = loadTarget(m, name)
				if err != nil {
					return ProjectInfo{}, err
				}
			}
		}
	} else if (!reload || a.loadError != "") && editCfg != nil && !editCfg.IsBench() {
		debug = editCfg
	}
	if debug != nil {
		if err := validateDebugTarget(debug); err != nil {
			if reload && a.config != nil {
				return ProjectInfo{}, err
			}
			// 保留可解析的 YAML 供配置页修复，不用非法消息表启动串口或演示。
			debug, loadError = nil, err.Error()
		}
	}
	keepSession := reload && a.config != nil && debug != nil &&
		sameMapping(a.manifest.Targets.Items[a.config.Target], m.Targets.Items[debug.Target])
	a.root, a.manifest, a.loadError = root, m, loadError
	a.failedRoot = ""
	a.editTarget, a.editConfig = edit, editCfg
	a.editEpoch++
	a.installDebugLocked(debug, keepSession)
	return a.projectInfo(), nil
}

func (a *App) SetEditTarget(target string) (ProjectInfo, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	m, err := a.currentManifest(target)
	if err != nil {
		return ProjectInfo{}, err
	}
	cfg, err := loadTarget(m, target)
	if err != nil {
		return ProjectInfo{}, err
	}
	a.editTarget, a.editConfig, a.loadError = target, cfg, ""
	a.editEpoch++
	return a.projectInfo(), nil
}

func (a *App) SetDebugTarget(target string) (ProjectInfo, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	var cfg *config.Config
	if target != "" {
		m, err := a.currentManifest(target)
		if err != nil {
			return ProjectInfo{}, err
		}
		cfg, err = loadTarget(m, target)
		if err != nil {
			return ProjectInfo{}, err
		}
		if err := validateDebugTarget(cfg); err != nil {
			return ProjectInfo{}, err
		}
	}
	if a.editConfig != nil {
		a.loadError = ""
	}
	a.installDebugLocked(cfg, false)
	return a.projectInfo(), nil
}

func validateDebugTarget(cfg *config.Config) error {
	if cfg.IsBench() {
		return errors.New("Bench 数据采集目标不支持 Debug 会话")
	}
	if problems := config.Validate(cfg); len(problems) > 0 {
		return fmt.Errorf("调试目标 %s 配置无效：%s", cfg.Target, problems[0].Error())
	}
	return nil
}

// 调试源切换前等旧生产者退出，并与正在推送的批次串行清空。原目标重载保留串口。
func (a *App) installDebugLocked(cfg *config.Config, keepSession bool) {
	restartDemo := keepSession && a.demo.Load()
	a.stopDemo()
	if !keepSession {
		_ = a.session.Disconnect()
	}
	a.config = cfg
	a.session.SetConfig(cfg)
	a.clearFrames()
	if restartDemo {
		a.startDemo()
	}
}

// 即使名称不同，共用同一配置的调试目标也要用自己的变体和输出目录重载。
func (a *App) refreshDebugLocked(m *config.Manifest, target string) error {
	edited, err := loadTarget(m, target)
	if err != nil {
		return err
	}
	a.editConfig = edited
	if a.config == nil {
		if a.loadError == "" || edited.IsBench() {
			return nil
		}
		// 默认目标首次加载时校验失败，保存修复后的配置可恢复调试。
		if err := validateDebugTarget(edited); err != nil {
			return err
		}
		a.loadError = ""
		a.installDebugLocked(edited, false)
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "reload")
		}
		return nil
	}
	if !sameConfigFile(edited.Path, a.config.Path) {
		return nil
	}
	name := a.config.Target
	if !sameMapping(a.manifest.Targets.Items[name], m.Targets.Items[name]) {
		return errors.New("调试目标映射已改变，请重新加载工程")
	}
	if name != target {
		edited, err = loadTarget(m, name)
		if err != nil {
			return err
		}
		if err := validateDebugTarget(edited); err != nil {
			return err
		}
	}
	// 只重新生成或修改设备、状态机等分区时，保留已采集的帧和演示循环。
	if reflect.DeepEqual(a.config.Host(), edited.Host()) && reflect.DeepEqual(a.config.Debug(), edited.Debug()) &&
		reflect.DeepEqual(a.config.VariableEntries(), edited.VariableEntries()) {
		a.config = edited
		a.session.SetConfig(edited)
		return nil
	}
	a.installDebugLocked(edited, true)
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "reload")
	}
	return nil
}

func sameConfigFile(left, right string) bool {
	if left == right {
		return true
	}
	l, le := os.Stat(left)
	r, re := os.Stat(right)
	return le == nil && re == nil && os.SameFile(l, r)
}

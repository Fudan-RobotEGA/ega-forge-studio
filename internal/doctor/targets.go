package doctor

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/cmake"
	"egaforge/studio/internal/config"
)

// VariantLabel 返回诊断报告中使用的固件用途说明。
func VariantLabel(t config.TargetManifest) string {
	switch t.ResolvedVariant() {
	case config.VariantCompetition:
		return "竞赛固件"
	case config.VariantBench:
		return "Bench 数据采集固件"
	default:
		return t.ResolvedVariant()
	}
}

type target struct {
	config.TargetManifest
	readable, safe bool
}

func (r *Report) checkTargets(m *config.Manifest, presets *cmake.Presets) []target {
	configs, dirs := map[string]string{}, map[string]string{}
	var targets []target
	for _, name := range r.Targets {
		t := target{TargetManifest: m.Targets.Items[name]}
		before := len(r.Checks)
		file, dir := path.Clean(t.Config), path.Clean(t.GeneratedDir)
		if other := configs[file]; other != "" {
			r.add("targets", Warn, "target.shared_config", name, file, "与目标 "+other+" 共用配置", "确认是否有意共用")
		}
		configs[file] = name
		if other := dirs[dir]; other != "" {
			r.add("targets", Warn, "target.generated_dir_conflict", name, dir, "与目标 "+other+" 共用生成目录", "切换目标时会覆盖原有产物，建议分开存放")
		}
		dirs[dir] = name
		if err := config.CheckConfigFile(r.Root, file); err != nil {
			r.add("targets", Error, "target.config_missing", name, file, err.Error(), "检查 targets."+name+".config 和文件权限")
		} else {
			t.readable = true
		}
		dirErr := config.CheckGeneratedDir(m, t.TargetManifest)
		if dirErr == nil {
			dirErr = config.CheckGeneratedIncludes(m.Root, t.TargetManifest)
		}
		if dirErr != nil {
			r.add("targets", Error, "target.generated_dir_invalid", name, dir, dirErr.Error(), "检查 targets."+name+".generated_dir；生成时会清理目录内的其他文件")
		} else {
			t.safe = true
		}
		if presets == nil {
			r.add("targets", Skip, "target.preset_skipped", name, "", "预设文件不可用", "")
		} else {
			r.preset(presets, t.TargetManifest, "preset", t.Preset)
			if t.DebugPreset != "" {
				r.preset(presets, t.TargetManifest, "debug_preset", t.DebugPreset)
			}
		}
		hasError := false
		for _, c := range r.Checks[before:] {
			if c.Status == Error {
				hasError = true
				break
			}
		}
		if !hasError {
			r.add("targets", OK, "target.valid", name, file, VariantLabel(t.TargetManifest)+"，构建预设 "+t.Preset, "")
		}
		targets = append(targets, t)
	}
	entries, err := os.ReadDir(filepath.Join(r.Root, "config", "targets"))
	if err != nil && !os.IsNotExist(err) {
		r.add("targets", Warn, "target.scan_failed", "", "config/targets", err.Error(), "检查目录权限")
	}
	for _, entry := range entries {
		file := path.Join("config/targets", entry.Name())
		ext := strings.ToLower(path.Ext(file))
		if !entry.IsDir() && (ext == ".yaml" || ext == ".yml") && configs[file] == "" {
			r.add("targets", Warn, "target.undeclared", "", file, "配置文件未在清单中声明", "检查 [targets] 或清理闲置配置")
		}
	}
	return targets
}

func (r *Report) preset(p *cmake.Presets, t config.TargetManifest, field, name string) {
	key := "targets." + t.Name + "." + field
	issue := func(status Status, id, msg string) {
		r.add("targets", status, "target."+id, t.Name, key, name+"："+msg, "核对 egaproject.toml 与 CMakePresets.json")
	}
	cfg, err := p.Configure(name)
	if err != nil {
		issue(Error, "preset_invalid", err.Error())
		return
	}
	build, err := p.BuildConfiguration(name)
	if err != nil {
		issue(Error, "build_preset_invalid", err.Error())
	} else if build != name {
		issue(Error, "build_preset_mismatch", fmt.Sprintf("build 预设指向 %q，应指向同名 configure 预设", build))
	}
	if cfg.Target != "" && cfg.Target != t.Name {
		issue(Warn, "preset_target", "EGA_CONFIG_TARGET="+cfg.Target+"，清单为 "+t.Name)
	}
	if cfg.Variant != "" && cfg.Variant != t.ResolvedVariant() {
		issue(Warn, "preset_variant", "EGA_FIRMWARE_VARIANT="+cfg.Variant+"，清单为 "+t.ResolvedVariant())
	}
	if file := cfg.ToolchainFile; file != "" {
		switch {
		case strings.Contains(file, "$"):
			issue(Skip, "toolchain_unresolved", "工具链文件路径含动态宏："+file)
		case filepath.IsAbs(file):
			if !isFile(file) {
				issue(Error, "toolchain_missing", "缺少工具链文件 "+file)
			}
		case !isFile(filepath.Join(cfg.BinaryDir, file)) && !isFile(filepath.Join(r.Root, file)):
			issue(Error, "toolchain_missing", "缺少工具链文件 "+file)
		}
	}
}

package doctor

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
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
		if err := checkConfigFile(r.Root, file); err != nil {
			r.add("targets", Error, "target.config_missing", name, file, err.Error(), "检查 targets."+name+".config 和文件权限")
		} else {
			t.readable = true
		}
		if err := checkGeneratedDir(m, t.TargetManifest, dir); err != nil {
			r.add("targets", Error, "target.generated_dir_invalid", name, dir, err.Error(), "检查 targets."+name+".generated_dir；生成时会清理目录内的其他文件")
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

func checkConfigFile(root, file string) error {
	if err := safePath(root, file); err != nil {
		return err
	}
	full := filepath.Join(root, file)
	if !isFile(full) {
		return fmt.Errorf("配置文件缺失或类型错误")
	}
	f, err := os.Open(full)
	if err != nil {
		return err
	}
	return f.Close()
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

func checkGeneratedDir(m *config.Manifest, t config.TargetManifest, dir string) error {
	if err := safePath(m.Root, dir); err != nil {
		return err
	}
	lower := strings.ToLower(dir)
	switch lower {
	case "app", "bench", "config", "config/targets", "config/fsm", "_bench", "_cmake", "_egadapter", "_third_party", "app/pipeline", "app/tasks", "app/fsm":
		return fmt.Errorf("生成目录指向源码或配置目录")
	}
	for _, name := range m.TargetNames() {
		other := m.Targets.Items[name]
		if strings.EqualFold(path.Dir(other.Config), dir) {
			return fmt.Errorf("生成目录包含目标配置文件 %s", other.Config)
		}
	}
	entries, err := os.ReadDir(filepath.Join(m.Root, dir))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("生成目录内含符号链接或特殊文件 %s", entry.Name())
		}
	}
	base, opposite := "app", "bench"
	if t.ResolvedVariant() == config.VariantBench {
		base, opposite = opposite, base
	}
	if lower == opposite+"/generated" {
		return fmt.Errorf("生成目录与变体 %s 冲突", t.ResolvedVariant())
	}
	if dir != base+"/generated" {
		return checkIncludes(m.Root, base)
	}
	return nil
}

// 自定义目录允许存在；只在对应变体的源文件中找到旧生成目录的直接引用时报告冲突。
func checkIncludes(root, base string) error {
	dirs := []string{"_egadapter", base}
	if base == "bench" {
		dirs = append(dirs, "_bench")
	}
	for _, dir := range dirs {
		prefix := base + "/"
		if dir == base {
			// 应用目录本身也是 include 搜索路径。
			prefix = "(?:" + prefix + ")?"
		}
		include := regexp.MustCompile(`(?m)^[ \t]*#[ \t]*include[ \t]*["<](` + prefix + `generated/[^">\r\n]+)[">]`)
		err := filepath.WalkDir(filepath.Join(root, dir), func(file string, entry fs.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() && entry.Name() == "generated" {
				return filepath.SkipDir
			}
			if !entry.Type().IsRegular() {
				return nil
			}
			switch filepath.Ext(file) {
			case ".c", ".cc", ".cpp", ".cxx", ".hpp", ".h":
				data, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				if match := include.FindSubmatch(data); match != nil {
					rel, relErr := filepath.Rel(root, file)
					if relErr != nil {
						rel = file
					}
					return fmt.Errorf("%s 仍引用 %s", filepath.ToSlash(rel), match[1])
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

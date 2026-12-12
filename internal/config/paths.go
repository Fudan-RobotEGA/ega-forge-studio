package config

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// CheckProjectPath 检查工程相对路径的每一级，拒绝越界、.git 和符号链接。
func CheckProjectPath(root, rel string) error {
	local := filepath.Clean(filepath.FromSlash(rel))
	if !filepath.IsLocal(local) || local == "." {
		return fmt.Errorf("路径必须位于工程内：%s", rel)
	}
	current := root
	for _, part := range strings.Split(local, string(filepath.Separator)) {
		if strings.EqualFold(strings.TrimRight(part, ". "), ".git") {
			return fmt.Errorf("路径涉及 .git 目录：%s", rel)
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("路径经过符号链接或特殊文件：%s", current)
		}
	}
	return nil
}

// CheckConfigFile 检查目标 YAML 的路径和可读性。
func CheckConfigFile(root, file string) error {
	if err := CheckProjectPath(root, file); err != nil {
		return err
	}
	full := filepath.Join(root, file)
	if info, err := os.Stat(full); err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("配置文件缺失或类型错误")
	}
	f, err := os.Open(full)
	if err != nil {
		return err
	}
	return f.Close()
}

func outputTarget(cfg *Config) (TargetManifest, error) {
	dir, err := filepath.Rel(cfg.Root, GeneratedDir(cfg))
	return TargetManifest{GeneratedDir: filepath.ToSlash(dir), Variant: cfg.ResolvedVariant()}, err
}

// CheckTargetIncludes 检查应用源码是否仍引用其他生成目录。
func CheckTargetIncludes(cfg *Config) error {
	item, err := outputTarget(cfg)
	if err != nil {
		return err
	}
	return CheckGeneratedIncludes(cfg.Root, item)
}

// CheckGenerationPaths 对实际写入目录做检查，包含清单中其他目标的配置文件。
func CheckGenerationPaths(cfg *Config) error {
	item, err := outputTarget(cfg)
	if err != nil {
		return err
	}
	m := cfg.manifest
	if m == nil {
		m = &Manifest{Root: cfg.Root}
	}
	if err := CheckGeneratedDir(m, item); err != nil {
		return fmt.Errorf("generated_dir %s：%w", item.GeneratedDir, err)
	}
	return CheckScaffoldPaths(cfg)
}

// CheckGeneratedDir 检查目标的受管目录，防止自动清理源码、配置或工程外文件。
func CheckGeneratedDir(m *Manifest, t TargetManifest) error {
	dir := path.Clean(t.GeneratedDir)
	if err := CheckProjectPath(m.Root, dir); err != nil {
		return err
	}
	lower := strings.ToLower(dir)
	switch lower {
	case "app", "bench", "config", "config/targets", "config/fsm", "_bench", "_cmake", "_egadapter", "_third_party", "app/pipeline", "app/tasks", "app/fsm":
		return fmt.Errorf("生成目录指向源码或配置目录")
	}
	for _, name := range m.TargetNames() {
		other := m.Targets.Items[name]
		if strings.EqualFold(path.Dir(path.Clean(other.Config)), dir) {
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
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".c", ".cc", ".cpp", ".cxx", ".yaml", ".yml", ".toml":
			return fmt.Errorf("生成目录含有源码或配置文件 %s", entry.Name())
		}
	}
	base, opposite := "app", "bench"
	if t.ResolvedVariant() == VariantBench {
		base, opposite = opposite, base
	}
	if lower == opposite+"/generated" {
		return fmt.Errorf("生成目录与变体 %s 冲突", t.ResolvedVariant())
	}
	return nil
}

// CheckScaffoldPaths 防止竞赛目标的脚手架或接线操作沿链接写到工程外。
func CheckScaffoldPaths(cfg *Config) error {
	if cfg.IsBench() {
		return nil
	}
	files := append(ScaffoldPaths(), "app/"+mainTemplateName)
	for _, name := range cfg.FsmNames() {
		if !ValidFsmName(name) {
			continue
		}
		files = append(files, "config/fsm/"+name+FsmFileExtension, "app/fsm/"+name+"_actions.hpp", "app/fsm/"+name+"_actions.cpp")
	}
	for _, file := range files {
		if err := CheckProjectPath(cfg.Root, file); err != nil {
			return err
		}
	}
	return nil
}

// CheckGeneratedIncludes 定位与自定义生成目录冲突的旧 include。
func CheckGeneratedIncludes(root string, t TargetManifest) error {
	base := "app"
	if t.ResolvedVariant() == VariantBench {
		base = "bench"
	}
	if path.Clean(t.GeneratedDir) == base+"/generated" {
		return nil
	}
	output := filepath.Join(root, filepath.FromSlash(t.GeneratedDir))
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
			if entry.IsDir() && (entry.Name() == "generated" || filepath.Clean(file) == output) {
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
				if match := include.FindStringSubmatch(CppSource(string(data))); match != nil {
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

package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

var targetPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// IsProjectRoot 判断 dir 是否为 EGA-Forge 项目根目录（包含 egaproject.toml 文件）。
func IsProjectRoot(dir string) bool {
	manifest, err := os.Stat(ManifestPath(dir))
	return err == nil && !manifest.IsDir()
}

// FindProjectRoot 从 start 向上查找包含 egaproject.toml 的 EGA-Forge 项目根目录。
func FindProjectRoot(start string) (string, error) {
	current, err := filepath.Abs(start)
	if err != nil {
		return "", &ConfigError{Message: err.Error()}
	}
	if info, statErr := os.Stat(current); statErr == nil && !info.IsDir() {
		current = filepath.Dir(current)
	}
	for {
		if IsProjectRoot(current) {
			return current, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", &ConfigError{Message: "未找到 egaproject.toml，当前不在 EGA-Forge 项目目录中；请在项目目录内执行，或使用 --root 指定目录"}
		}
		current = parent
	}
}

// ConfigFilePath 根据项目根目录的 egaproject.toml 返回目标配置文件的绝对路径。
func ConfigFilePath(root, target string) (string, error) {
	manifest, err := LoadManifest(root)
	if err != nil {
		return "", err
	}
	if target == "" {
		target = manifest.Targets.Default
	}
	item, err := manifest.Target(target)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.FromSlash(item.Config)), nil
}

// Load 根据项目根目录的 egaproject.toml 读取并解析目标配置。
// 当 target 为空时自动使用 [targets].default。
func Load(root, target string) (*Config, error) {
	manifest, err := LoadManifest(root)
	if err != nil {
		return nil, err
	}
	return LoadFromManifest(manifest, target)
}

// LoadFromManifest 按已加载的 Manifest 读取并解析目标配置。
func LoadFromManifest(manifest *Manifest, target string) (*Config, error) {
	if manifest == nil {
		return nil, &ConfigError{Message: "项目清单未加载"}
	}
	if target == "" {
		target = manifest.Targets.Default
	}
	item, err := manifest.Target(target)
	if err != nil {
		return nil, err
	}
	filePath := filepath.Join(manifest.Root, filepath.FromSlash(item.Config))
	source, err := os.ReadFile(filePath)
	if err != nil {
		return nil, &ConfigError{Message: "目标配置不存在: " + filePath}
	}
	cfg, err := Parse(manifest.Root, filePath, target, source)
	if err != nil {
		return nil, err
	}
	cfg.Variant = item.ResolvedVariant()
	cfg.GeneratedDir = filepath.Join(manifest.Root, filepath.FromSlash(item.GeneratedDir))
	return cfg, nil
}

// Parse 解析已读取的配置内容。
func Parse(root, filePath, target string, source []byte) (*Config, error) {
	value, err := Decode(source)
	if err != nil {
		var configErr *ConfigError
		if errors.As(err, &configErr) {
			return nil, err
		}
		return nil, &ConfigError{Message: "YAML 配置格式错误: " + filePath + "\n" + err.Error()}
	}
	values := object(value)
	if values == nil {
		return nil, &ConfigError{Message: "配置根节点必须是对象: " + filePath}
	}
	return &Config{Root: root, Path: filePath, Target: target, Values: values}, nil
}

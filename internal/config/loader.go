package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

var targetPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// IsProjectRoot 判断 dir 是否为 EGA Forge 项目根目录（同时包含 CMakeLists.txt 与 config/targets 目录）。
func IsProjectRoot(dir string) bool {
	cmake, err := os.Stat(filepath.Join(dir, "CMakeLists.txt"))
	if err != nil || cmake.IsDir() {
		return false
	}
	targets, err := os.Stat(filepath.Join(dir, "config", "targets"))
	return err == nil && targets.IsDir()
}

// FindProjectRoot 从 start 向上查找 EGA Forge 项目根目录。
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
			return "", &ConfigError{Message: "未找到项目根目录，请在项目目录内执行，或使用 --root / EGA_ROOT 指定目录"}
		}
		current = parent
	}
}

// ConfigFilePath 返回目标配置文件的绝对路径。
func ConfigFilePath(root, target string) (string, error) {
	if !targetPattern.MatchString(target) {
		return "", &ConfigError{Message: "目标名称非法: " + target}
	}
	return filepath.Join(root, "config", "targets", target+".yaml"), nil
}

// Load 读取并解析目标配置。
func Load(root, target string) (*Config, error) {
	filePath, err := ConfigFilePath(root, target)
	if err != nil {
		return nil, err
	}
	source, err := os.ReadFile(filePath)
	if err != nil {
		return nil, &ConfigError{Message: "目标配置不存在: " + filePath}
	}
	return Parse(root, filePath, target, source)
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

// Package migrate 实现旧版 EGA-Forge 工程（0.3.x / 0.4.x）向新版 egaproject.toml 结构的离线规划与迁移。
package migrate

import (
	"os"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
)

// IsLegacyProject 判断目录是否为缺少 egaproject.toml 的旧版 EGA-Forge 工程（0.3.x / 0.4.x）。
func IsLegacyProject(dir string) bool {
	if dir == "" {
		return false
	}
	if _, err := os.Lstat(config.ManifestPath(dir)); err == nil {
		return false
	}
	return isDir(filepath.Join(dir, "_ega")) &&
		isFile(filepath.Join(dir, "CMakeLists.txt")) &&
		isDir(filepath.Join(dir, "config", "targets"))
}

// FindLegacyRoot 从 start 向上逐级查找旧版 EGA-Forge 工程根目录。
// 若途中遇到 egaproject.toml，说明已在现代工程内，直接返回未找到。
func FindLegacyRoot(start string) (string, bool) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", false
	}
	if !info.IsDir() {
		dir = filepath.Dir(dir)
	}
	for {
		if _, err := os.Lstat(config.ManifestPath(dir)); err == nil {
			return "", false
		}
		if IsLegacyProject(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// ReadLegacyVersion 读取旧版工程根目录的 VERSION 文件内容；不存在或为空时返回空串。
func ReadLegacyVersion(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func isDir(file string) bool {
	info, err := os.Stat(file)
	return err == nil && info.IsDir()
}

func isFile(file string) bool {
	info, err := os.Stat(file)
	return err == nil && info.Mode().IsRegular()
}

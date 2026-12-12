// Package projectinit 负责识别初始化目录、校验模板并安装项目文件。
package projectinit

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/migrate"
)

type Mode string

const (
	ModeTemplate Mode = "template"
	ModeAdopt    Mode = "adopt"
	ModeRobot    Mode = "robot"
)

type DirStatus struct {
	Root      string
	Mode      Mode
	Manifest  *config.Manifest
	HasGitDir bool
}

// ResolveDir 解析已存在的父目录（包括目录联接），允许末尾有尚未创建的路径。
func ResolveDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for current := abs; ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if os.IsNotExist(err) && filepath.Dir(current) != current {
			continue
		}
		if err != nil {
			return "", err
		}
		if current == abs && !info.IsDir() {
			return "", fmt.Errorf("目标路径须为真实目录：%s", abs)
		}
		base, err := filepath.EvalSymlinks(current)
		if err != nil {
			return "", err
		}
		rel, err := filepath.Rel(current, abs)
		if err != nil {
			return "", err
		}
		return filepath.Join(base, rel), nil
	}
}

func checkLocation(root string) error {
	if filepath.Dir(root) == root {
		return fmt.Errorf("请在文件系统根目录下新建项目子目录：%s", root)
	}
	info, err := os.Stat(root)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if info != nil {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		protected := []string{home, os.TempDir()}
		for _, name := range []string{"Desktop", "Documents", "Downloads", "桌面", "文档", "下载"} {
			protected = append(protected, filepath.Join(home, name))
		}
		for _, path := range protected {
			if other, err := os.Stat(path); err == nil && os.SameFile(info, other) {
				return fmt.Errorf("为保护个人文件，请在 %s 下新建项目子目录", root)
			}
		}
	}
	for dir := root; ; dir = filepath.Dir(dir) {
		if strings.EqualFold(strings.TrimRight(filepath.Base(dir), ". "), ".git") {
			return fmt.Errorf("请在 .git 目录之外初始化项目：%s", root)
		}
		if dir != root {
			_, err := os.Lstat(config.ManifestPath(dir))
			if err == nil || migrate.IsLegacyProject(dir) {
				return fmt.Errorf("目标目录位于已有 EGA-Forge 项目 %s 内，请在项目外新建目录", dir)
			}
			if !os.IsNotExist(err) {
				return err
			}
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// InspectDir 仅允许新目录、空目录、仅含 .git 的候选仓库和结构完整的项目。
// 仅含 .git 时由 CLI 进一步检查 Git 历史和暂存区。
func InspectDir(dir, cliVersion string) (*DirStatus, error) {
	root, err := ResolveDir(dir)
	if err != nil {
		return nil, err
	}
	if err := checkLocation(root); err != nil {
		return nil, err
	}
	st := &DirStatus{Root: root, Mode: ModeTemplate}
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if git, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
		if !git.IsDir() && !git.Mode().IsRegular() {
			return nil, errors.New(".git 路径异常，请检查仓库")
		}
		st.HasGitDir = true
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if len(entries) == 0 || (len(entries) == 1 && st.HasGitDir && entries[0].IsDir()) {
		return st, nil
	}
	if _, err := os.Lstat(config.ManifestPath(root)); os.IsNotExist(err) {
		if migrate.IsLegacyProject(root) {
			return nil, errors.New("检测到旧版 EGA-Forge 项目，请运行 ega migrate 迁移项目")
		}
		return nil, fmt.Errorf("目录 %s 非空，且未识别到 EGA-Forge 项目。请在空目录运行 ega init，或使用 ega init <新目录>", root)
	} else if err != nil {
		return nil, err
	}
	st.Manifest, err = LoadProject(root, cliVersion)
	if err != nil {
		return nil, err
	}
	st.Mode = ModeAdopt
	if st.Manifest.Project.Type == config.ProjectTypeRobot {
		st.Mode = ModeRobot
	}
	return st, nil
}

// LoadProject 对下载的模板与已有项目采用相同的结构、路径和版本检查。
func LoadProject(root, cliVersion string) (*config.Manifest, error) {
	if err := config.CheckConfigFile(root, config.ManifestFileName); err != nil {
		return nil, fmt.Errorf("请检查 %s：%w", config.ManifestPath(root), err)
	}
	m, err := config.LoadManifest(root)
	if err != nil {
		return nil, fmt.Errorf("请修复项目清单：%w", err)
	}
	if err := m.CheckMinCLIVersion(cliVersion); err != nil {
		return nil, err
	}
	if m.Project.Type == config.ProjectTypeForge {
		if cmp, ok := config.CompareSemVerStrings(m.Forge.Version, "0.5.0"); !ok || cmp < 0 {
			return nil, fmt.Errorf("初始化需要 v0.5.0 或更新的模板，当前版本为 %s", m.Forge.Version)
		}
	}
	for _, dir := range []string{"_cmake", "_egadapter", "app"} {
		if err := config.CheckProjectPath(root, dir); err != nil {
			return nil, err
		}
		if info, err := os.Stat(filepath.Join(root, dir)); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("EGA-Forge 项目缺少目录 %s/", dir)
		}
	}
	for _, file := range []string{"CMakeLists.txt", "CMakePresets.json", m.Targets.Items[m.Targets.Default].Config} {
		if err := config.CheckConfigFile(root, file); err != nil {
			return nil, fmt.Errorf("请检查项目文件 %s：%w", file, err)
		}
	}
	return m, nil
}

// CopyTemplate 安装已在临时目录完成配置、生成和校验的模板。独占创建每个条目，
// 遇到冲突时只清理本次新建的文件和空目录，保留原有 .git 和并发新增的文件。
func CopyTemplate(dst, src string) (files []string, err error) {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var created []string
	defer func() {
		if err != nil {
			for i := len(created) - 1; i >= 0; i-- {
				_ = root.Remove(created[i])
			}
		}
	}()
	err = filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == src {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		switch strings.ToLower(rel) {
		case ".git", "changelog.md", "license", "agents.md", "doc":
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if err := root.Mkdir(rel, 0o755); err != nil {
				return err
			}
			created = append(created, rel)
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("模板包含符号链接或特殊文件：%s", rel)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			return err
		}
		created = append(created, rel)
		files = append(files, filepath.ToSlash(rel))
		_, copyErr := io.Copy(out, in)
		return errors.Join(copyErr, out.Close())
	})
	return files, err
}

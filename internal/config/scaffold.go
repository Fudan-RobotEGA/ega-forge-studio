package config

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	appTemplatesRoot = "templates/app"
	mainTemplateName = "main.cpp.template"
)

//go:embed templates/app
var embeddedAppTemplates embed.FS

type scaffoldFile struct {
	path     string
	contents []byte
}

var scaffoldFiles = mustLoadScaffoldFiles()

func mustLoadScaffoldFiles() []scaffoldFile {
	var files []scaffoldFile
	err := fs.WalkDir(embeddedAppTemplates, appTemplatesRoot, func(entryPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		relative := strings.TrimPrefix(entryPath, appTemplatesRoot+"/")
		if relative == mainTemplateName {
			return nil
		}
		contents, err := embeddedAppTemplates.ReadFile(entryPath)
		if err != nil {
			return err
		}
		files = append(files, scaffoldFile{
			path:     relative,
			contents: contents,
		})
		return nil
	})
	if err != nil {
		panic("加载内置 app 脚手架模板失败: " + err.Error())
	}
	return files
}

// ScaffoldPaths 返回竞赛脚手架会补齐的相对路径，供只读诊断使用。
func ScaffoldPaths() []string {
	paths := []string{"app/main.cpp"}
	for _, file := range scaffoldFiles {
		paths = append(paths, path.Join("app", file.path))
	}
	return paths
}

// CheckScaffoldIncludes 为使用自定义生成目录的目标检查将要补齐的脚手架。
// 已存在的应用文件不由脚手架写入，直接由 CheckGeneratedIncludes 诊断。
func CheckScaffoldIncludes(root string) error {
	include := regexp.MustCompile(`(?m)^[ \t]*#[ \t]*include[ \t]*["<]((?:app/)?generated/[^">\r\n]+)[">]`)
	var conflicts []string
	for _, file := range scaffoldFiles {
		exists, err := pathExists(filepath.Join(root, "app", file.path))
		if err != nil {
			return err
		}
		if !exists && include.Match(file.contents) {
			conflicts = append(conflicts, path.Join("app", file.path))
		}
	}
	exists, err := pathExists(filepath.Join(root, "app", "main.cpp"))
	if err != nil {
		return err
	}
	if !exists {
		data, err := mainTemplate(root)
		if err != nil {
			return err
		}
		if include.Match(data) {
			conflicts = append(conflicts, "app/main.cpp")
		}
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("以下脚手架模板仍引用 generated/：%s", strings.Join(conflicts, "、"))
	}
	return nil
}

func mainTemplate(root string) ([]byte, error) {
	contents, err := os.ReadFile(filepath.Join(root, "app", mainTemplateName))
	if errors.Is(err, fs.ErrNotExist) {
		contents, err = embeddedAppTemplates.ReadFile(path.Join(appTemplatesRoot, mainTemplateName))
	}
	if err != nil {
		return nil, &ConfigError{Message: "读取 main.cpp 模板失败: " + err.Error()}
	}
	return contents, nil
}

// ScaffoldProject 使用默认生成目录补齐缺失的 app 模板文件。
func ScaffoldProject(root string) ([]string, error) {
	return scaffoldProject(&Config{Root: root})
}

// generatedPrefix 返回由应用源文件引用本目标头文件时的路径前缀。
func generatedPrefix(cfg *Config, source string) (string, error) {
	dir := GeneratedDir(cfg)
	if dir == filepath.Join(cfg.Root, "app", "generated") {
		return "generated/", nil
	}
	rel, err := filepath.Rel(filepath.Dir(source), dir)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel) + "/", nil
}

var scaffoldInclude = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*include[ \t]*["<](?:app/)?generated/`)

// 只改即将新建的文件。已有业务源码由用户维护。
func writeScaffold(cfg *Config, file string, contents []byte) error {
	prefix, err := generatedPrefix(cfg, file)
	if err != nil {
		return err
	}
	if prefix != "generated/" {
		contents = scaffoldInclude.ReplaceAllFunc(contents, func(match []byte) []byte {
			return []byte(string(match[:strings.IndexAny(string(match), `"<`)+1]) + prefix)
		})
	}
	return os.WriteFile(file, contents, 0o644)
}

func scaffoldProject(cfg *Config) ([]string, error) {
	root := cfg.Root
	appDirectory := filepath.Join(root, "app")
	for _, directory := range []string{"pipeline", "tasks"} {
		if err := os.MkdirAll(filepath.Join(appDirectory, directory), 0o755); err != nil {
			return nil, &ConfigError{Message: "创建 app/" + directory + " 目录失败: " + err.Error()}
		}
	}

	created := make([]string, 0, len(scaffoldFiles)+1)
	for _, file := range scaffoldFiles {
		target := filepath.Join(appDirectory, filepath.FromSlash(file.path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, &ConfigError{Message: "创建目录 " + filepath.Dir(target) + " 失败: " + err.Error()}
		}
		exists, err := pathExists(target)
		if err != nil {
			return nil, err
		}
		if exists {
			continue
		}
		if err := writeScaffold(cfg, target, file.contents); err != nil {
			return nil, &ConfigError{Message: "写入 " + target + " 失败: " + err.Error()}
		}
		created = append(created, target)
	}

	mainPath := filepath.Join(appDirectory, "main.cpp")
	exists, err := pathExists(mainPath)
	if err != nil {
		return nil, err
	}
	if !exists {
		contents, readErr := mainTemplate(root)
		if readErr != nil {
			return nil, readErr
		}
		if err := writeScaffold(cfg, mainPath, contents); err != nil {
			return nil, &ConfigError{Message: "写入 " + mainPath + " 失败: " + err.Error()}
		}
		created = append(created, mainPath)
	}
	return created, nil
}

// ScaffoldFsmActions 补齐状态机的动作类骨架，返回新建的文件路径。
//
// 动作类归用户所有：这里只写一份起点（类骨架 + 契约声明 + 空实现），
// 已存在的文件一律不动。契约缺成员由编译器报错，不由脚手架覆盖。
func ScaffoldFsmActions(root string, machines []*FsmMachine) ([]string, error) {
	created := make([]string, 0, len(machines)*2)
	for _, machine := range machines {
		directory := filepath.Join(root, "app", "fsm")
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return nil, &ConfigError{Message: "创建 app/fsm 目录失败: " + err.Error()}
		}
		sources := []struct {
			name     string
			contents string
		}{
			{machine.Name + "_actions.hpp", RenderFsmActionsHeader(machine)},
			{machine.Name + "_actions.cpp", RenderFsmActionsSource(machine)},
		}
		for _, source := range sources {
			target := filepath.Join(directory, source.name)
			exists, err := pathExists(target)
			if err != nil {
				return nil, err
			}
			if exists {
				continue
			}
			if err := os.WriteFile(target, []byte(source.contents), 0o644); err != nil {
				return nil, &ConfigError{Message: "写入 " + target + " 失败: " + err.Error()}
			}
			created = append(created, target)
		}
	}
	return created, nil
}

func pathExists(target string) (bool, error) {
	_, err := os.Stat(target)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return false, &ConfigError{Message: "检查 " + target + " 失败: " + err.Error()}
}

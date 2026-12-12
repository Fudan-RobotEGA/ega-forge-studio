package config

import (
	"embed"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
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

// ScaffoldProject 补齐缺失的 app 模板文件，返回新建的文件路径。
func ScaffoldProject(root string) ([]string, error) {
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
		if err := os.WriteFile(target, file.contents, 0o644); err != nil {
			return nil, &ConfigError{Message: "写入 " + target + " 失败: " + err.Error()}
		}
		created = append(created, target)
	}

	templatePath := filepath.Join(appDirectory, mainTemplateName)
	mainPath := filepath.Join(appDirectory, "main.cpp")
	exists, err := pathExists(mainPath)
	if err != nil {
		return nil, err
	}
	if !exists {
		contents, readErr := os.ReadFile(templatePath)
		if readErr != nil {
			if !errors.Is(readErr, fs.ErrNotExist) {
				return nil, &ConfigError{Message: "读取模板 " + templatePath + " 失败: " + readErr.Error()}
			}
			embeddedPath := path.Join(appTemplatesRoot, mainTemplateName)
			contents, readErr = embeddedAppTemplates.ReadFile(embeddedPath)
			if readErr != nil {
				return nil, &ConfigError{Message: "读取内置模板 " + embeddedPath + " 失败: " + readErr.Error()}
			}
		}
		if err := os.WriteFile(mainPath, contents, 0o644); err != nil {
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

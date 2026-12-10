package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"egaforge/studio/internal/config"
)

// 状态机页的绑定。配置是纯文本 Mermaid，界面只做「文本 + 预览 +
// 只读摘要」，不产生第二份真相：保存写回同一个文件。

// fsmNamePattern 匹配状态机名字。
var fsmNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// FsmFileInfo 是状态机文件在界面上的条目。
type FsmFileInfo struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Exists     bool   `json:"exists"`
	Referenced bool   `json:"referenced"`
}

// FsmStateView 是状态表的一行。
type FsmStateView struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"` // state | via
	Action    string `json:"action"`
	Update    string `json:"update"`
	Outgoing  int    `json:"outgoing"`
	Reachable bool   `json:"reachable"`
}

// FsmEdgeView 是边表的一行。
type FsmEdgeView struct {
	From    string `json:"from"`
	To      string `json:"to"`
	When    string `json:"when"`
	Timeout int64  `json:"timeout"`
	Via     string `json:"via"`
}

// FsmSummary 是状态机的只读结构摘要。
type FsmSummary struct {
	Name     string         `json:"name"`
	States   []FsmStateView `json:"states"`
	Edges    []FsmEdgeView  `json:"edges"`
	Guards   []string       `json:"guards"`
	Updates  []string       `json:"updates"`
	Actions  []string       `json:"actions"`
	Warnings []string       `json:"warnings"`
	Error    string         `json:"error"`
}

// FsmFileView 是状态机文件的完整快照。
type FsmFileView struct {
	Name    string     `json:"name"`
	Path    string     `json:"path"`
	Text    string     `json:"text"`
	Summary FsmSummary `json:"summary"`
}

// summarizeFsm 把解析结果整理成界面用的摘要；解析失败时只带一条错误。
func summarizeFsm(name string, machine *config.FsmMachine, parseErr error) FsmSummary {
	summary := FsmSummary{
		Name:     name,
		States:   []FsmStateView{},
		Edges:    []FsmEdgeView{},
		Guards:   []string{},
		Updates:  []string{},
		Actions:  []string{},
		Warnings: []string{},
	}
	if parseErr != nil {
		summary.Error = parseErr.Error()
		return summary
	}
	reachable := machine.ReachableStates()
	outgoing := map[string]int{}
	for _, edge := range machine.Edges {
		outgoing[edge.From]++
	}
	for _, state := range machine.Order {
		kind := "state"
		action := ""
		update := ""
		if machine.States[state].Via != "" {
			kind = "via"
			action = machine.States[state].Via
		} else {
			update = "update_" + state
		}
		summary.States = append(summary.States, FsmStateView{
			Name:      state,
			Kind:      kind,
			Action:    action,
			Update:    update,
			Outgoing:  outgoing[state],
			Reachable: reachable[state],
		})
	}
	for _, edge := range machine.Edges {
		summary.Edges = append(summary.Edges, FsmEdgeView{
			From:    edge.From,
			To:      edge.To,
			When:    edge.When,
			Timeout: edge.TimeoutMs,
			Via:     edge.Via,
		})
	}
	summary.Guards = append(summary.Guards, machine.Guards...)
	summary.Updates = append(summary.Updates, machine.Updates...)
	summary.Actions = append(summary.Actions, machine.Actions...)
	summary.Warnings = append(summary.Warnings, machine.Warnings...)
	return summary
}

// fsmRoot 返回项目根目录。
func (a *App) fsmRoot() (string, error) {
	return a.projectRoot()
}

// FsmFiles 列出 config/fsm 下的状态机文件。
func (a *App) FsmFiles() ([]FsmFileInfo, error) {
	root, err := a.fsmRoot()
	if err != nil {
		return nil, err
	}
	names, err := config.FsmNames(root)
	if err != nil {
		return nil, err
	}
	referenced := map[string]bool{}
	if loaded, loadErr := config.Load(root, "robot"); loadErr == nil {
		for _, name := range loaded.FsmNames() {
			referenced[name] = true
		}
	}
	files := make([]FsmFileInfo, 0, len(names))
	for _, name := range names {
		files = append(files, FsmFileInfo{
			Name:       name,
			Path:       filepath.ToSlash(filepath.Join("config", config.FsmDirectory, name+config.FsmFileExtension)),
			Exists:     true,
			Referenced: referenced[name],
		})
	}
	return files, nil
}

// FsmCandidates 列出 config/fsm 下的状态机名字，不看引用情况。
//
// 配置页用它给出「可以添加哪些」的候选：引用关系由目标配置自己决定。
func (a *App) FsmCandidates() ([]string, error) {
	root, err := a.fsmRoot()
	if err != nil {
		return nil, err
	}
	return config.FsmNames(root)
}

// FsmRead 读取一个状态机文件并给出结构摘要。
func (a *App) FsmRead(name string) (FsmFileView, error) {
	root, err := a.fsmRoot()
	if err != nil {
		return FsmFileView{}, err
	}
	if !fsmNamePattern.MatchString(name) {
		return FsmFileView{}, errors.New("状态机名字只能是小写字母、数字和下划线，且以字母开头")
	}
	path := config.FsmFilePath(root, name)
	source, readErr := os.ReadFile(path)
	if readErr != nil {
		return FsmFileView{}, errors.New("状态机文件不存在：" + filepath.ToSlash(
			filepath.Join("config", config.FsmDirectory, name+config.FsmFileExtension)))
	}
	machine, parseErr := config.ParseFsm(path, name, source)
	return FsmFileView{
		Name:    name,
		Path:    filepath.ToSlash(filepath.Join("config", config.FsmDirectory, name+config.FsmFileExtension)),
		Text:    strings.ReplaceAll(string(source), "\r\n", "\n"),
		Summary: summarizeFsm(name, machine, parseErr),
	}, nil
}

// FsmAnalyze 只解析不写盘：编辑器里的实时预览与摘要走这条路径。
func (a *App) FsmAnalyze(name, text string) FsmSummary {
	if !fsmNamePattern.MatchString(name) {
		return summarizeFsm(name, nil, errors.New("状态机名字只能是小写字母、数字和下划线，且以字母开头"))
	}
	machine, parseErr := config.ParseFsm("config/fsm/"+name+config.FsmFileExtension, name, []byte(text))
	return summarizeFsm(name, machine, parseErr)
}

// FsmSave 写回状态机文件，并重新生成目标产物。
func (a *App) FsmSave(name, text string) (FsmFileView, error) {
	root, err := a.fsmRoot()
	if err != nil {
		return FsmFileView{}, err
	}
	if !fsmNamePattern.MatchString(name) {
		return FsmFileView{}, errors.New("状态机名字只能是小写字母、数字和下划线，且以字母开头")
	}
	path := config.FsmFilePath(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return FsmFileView{}, err
	}
	data := []byte(strings.ReplaceAll(text, "\r\n", "\n"))
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return FsmFileView{}, err
	}
	// 文件可能被目标引用：写完就重新生成，保证 app/generated/ 与磁盘一致。
	if loaded, loadErr := config.Load(root, "robot"); loadErr == nil {
		if _, generateErr := config.Generate(loaded, true); generateErr != nil {
			return FsmFileView{}, generateErr
		}
	}
	return a.FsmRead(name)
}

// FsmSetReferenced 增删一个状态机在 robot.yaml fsm 段里的引用。
//
// 引用决定这个状态机会不会被生成：引用了就产出头文件与动作骨架，不引用
// 就不产出。取消引用时把已经生成的头文件删掉，用户自己的动作实现留着。
func (a *App) FsmSetReferenced(name string, referenced bool) ([]FsmFileInfo, error) {
	root, err := a.fsmRoot()
	if err != nil {
		return nil, err
	}
	if !fsmNamePattern.MatchString(name) {
		return nil, errors.New("状态机名字只能是小写字母、数字和下划线，且以字母开头")
	}
	path := config.FsmFilePath(root, name)
	source, readErr := os.ReadFile(path)
	if readErr != nil {
		return nil, errors.New("状态机文件不存在：" + filepath.ToSlash(
			filepath.Join("config", config.FsmDirectory, name+config.FsmFileExtension)))
	}
	if referenced {
		// 引用前先确认图能解析：不然引用写进去了，生成却过不去。
		if _, parseErr := config.ParseFsm(path, name, source); parseErr != nil {
			return nil, parseErr
		}
	} else {
		// 移除会删掉生成头文件；app 代码还在 include 它的话，固件就编译不过了。
		if where, used := fsmUsedByApp(root, name); used {
			return nil, errors.New(where + " 还在用这个状态机，移除引用会让固件编译不过；先改代码再移除")
		}
	}
	if err := setFsmReference(root, name, referenced); err != nil {
		return nil, err
	}
	loaded, loadErr := config.Load(root, "robot")
	if loadErr != nil {
		return nil, loadErr
	}
	if _, generateErr := config.Generate(loaded, true); generateErr != nil {
		return nil, generateErr
	}
	// 接线是固定的三行：引用了就要补上，不引用也留着（聚合头永远存在）。
	if wiringErr := syncFsmWiring(root); wiringErr != nil {
		return nil, wiringErr
	}
	if !referenced {
		// 这个状态机不再参与生成，头文件跟着走；动作实现是用户自己的，留着。
		_ = os.Remove(config.FsmGeneratedPath(root, name))
	}
	return a.FsmFiles()
}

// FsmCreate 新建一个状态机文件，并把名字登记到 robot.yaml 的 fsm 段。
//
// 登记是为了让生成器立刻产出状态机头文件与动作骨架；这一项随时可以在 YAML
// 里删掉，能力本来就是可选的。
func (a *App) FsmCreate(name string) (FsmFileView, error) {
	root, err := a.fsmRoot()
	if err != nil {
		return FsmFileView{}, err
	}
	if !fsmNamePattern.MatchString(name) {
		return FsmFileView{}, errors.New("状态机名字只能是小写字母、数字和下划线，且以字母开头")
	}
	path := config.FsmFilePath(root, name)
	if _, statErr := os.Stat(path); statErr == nil {
		return FsmFileView{}, errors.New("状态机文件已存在：" + filepath.ToSlash(
			filepath.Join("config", config.FsmDirectory, name+config.FsmFileExtension)))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return FsmFileView{}, err
	}
	if err := os.WriteFile(path, []byte(fsmTemplate(name)), 0o644); err != nil {
		return FsmFileView{}, err
	}
	if err := setFsmReference(root, name, true); err != nil {
		return FsmFileView{}, err
	}
	// 新登记的状态机立刻生成：头文件与动作骨架一起落地。
	if loaded, loadErr := config.Load(root, "robot"); loadErr == nil {
		if _, generateErr := config.Generate(loaded, true); generateErr != nil {
			return FsmFileView{}, generateErr
		}
		// 新建即引用，应用侧的接线一并补上。
		if wiringErr := syncFsmWiring(root); wiringErr != nil {
			return FsmFileView{}, wiringErr
		}
	}
	return a.FsmRead(name)
}

// fsmUsedByApp 报告 app/ 下的用户代码是不是还在引用这个状态机的生成头文件，
// 返回命中的文件相对路径。
//
// app/generated 与 app/fsm 是受管目录，不算用户代码。
func fsmUsedByApp(root, name string) (string, bool) {
	marker := "fsm_" + name + "_generated.hpp"
	found := ""
	_ = filepath.WalkDir(filepath.Join(root, "app"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if entry.IsDir() {
			if entry.Name() == "generated" || entry.Name() == "fsm" {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".hpp" && filepath.Ext(path) != ".cpp" {
			return nil
		}
		source, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		if strings.Contains(string(source), marker) {
			found, _ = filepath.Rel(root, path)
		}
		return nil
	})
	if found == "" {
		return "", false
	}
	return filepath.ToSlash(found), true
}

// checkRemovedFsm 报出「被移出引用、但 app 代码还在 include 它」的状态机。
//
// 移出引用会让生成器删掉对应的头文件，app 代码就编译不过了；这种改动要先改代码。
func checkRemovedFsm(root string, before []string, after []string) []config.Error {
	kept := make(map[string]bool, len(after))
	for _, name := range after {
		kept[name] = true
	}
	problems := make([]config.Error, 0, 2)
	for _, name := range before {
		if kept[name] {
			continue
		}
		if where, used := fsmUsedByApp(root, name); used {
			problems = append(problems, config.Error{
				Path: "fsm." + name,
				Message: where + " 还在 include 这个状态机的生成头文件，" +
					"移除引用会让固件编译不过；先改代码再移除",
			})
		}
	}
	return problems
}

// setFsmReference 增删 robot.yaml 的 fsm 段里的一个名字。
//
// 用 YAML 节点补丁写回，注释、键顺序与其它段一个字节都不动。
func setFsmReference(root, name string, referenced bool) error {
	document, err := config.OpenDocument(root, "robot")
	if err != nil {
		return err
	}
	names := []string{}
	if loaded, loadErr := config.Load(root, "robot"); loadErr == nil {
		names = loaded.FsmNames()
	}
	updated := make([]string, 0, len(names)+1)
	found := false
	for _, existing := range names {
		if existing == name {
			found = true
			if !referenced {
				continue
			}
		}
		updated = append(updated, existing)
	}
	if referenced && !found {
		updated = append(updated, name)
	}
	if err := document.Set(updated, "fsm"); err != nil {
		return err
	}
	_, err = document.Save(document.Revision())
	return err
}

// fsmTemplate 是新建状态机时写入的初始内容。
func fsmTemplate(name string) string {
	return "# " + name + " 状态机\n" +
		"#\n" +
		"# 正文里第一个 ```mermaid 代码块就是状态图。边标签里只有三种机器属性：\n" +
		"# when(条件) 是守卫，timeout(毫秒) 是源状态驻留超时，via(动作...) 是这一跳\n" +
		"# 经过的过渡动作；其余文字只是文档。\n" +
		"#\n" +
		"# 边标签语法与展开规则见 doc/design/state_machine.md。\n" +
		"\n" +
		"```mermaid\n" +
		"stateDiagram-v2\n" +
		"    direction TB\n" +
		"\n" +
		"    [*] --> idle\n" +
		"\n" +
		"    idle --> run : when(start_requested)\n" +
		"    run --> idle : timeout(1000)\n" +
		"```\n"
}

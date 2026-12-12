package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"egaforge/studio/internal/config"
)

// 状态机页的绑定。配置是纯文本 Mermaid，界面只做「文本 + 预览 +
// 只读摘要」，不产生第二份真相：保存写回同一个文件。

// fsmNamePattern 匹配状态机名字。
var fsmNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

const invalidFsmName = "状态机名字只能是小写字母、数字和下划线，且以字母开头"

// FsmFileInfo 是状态机文件在界面上的条目。
type FsmFileInfo struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Exists     bool   `json:"exists"`
	Referenced bool   `json:"referenced"`
}

// FsmList 的版本对应目标 YAML，独立于共享 Markdown 的版本。
type FsmList struct {
	Files    []FsmFileInfo `json:"files"`
	Mapping  string        `json:"mapping"`
	Revision string        `json:"revision"`
}

// FsmResult 区分写入、生成和接线的结果。AffectedTargets 只列出需另行生成的其他目标。
type FsmResult struct {
	Status          string   `json:"status"`
	Message         string   `json:"message"`
	Warnings        []string `json:"warnings"`
	Confirmation    string   `json:"confirmation"`
	GenerateError   string   `json:"generateError"`
	WiringError     string   `json:"wiringError"`
	AffectedTargets []string `json:"affectedTargets"`
	Generated       []string `json:"generated"`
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
	Name     string     `json:"name"`
	Path     string     `json:"path"`
	Revision string     `json:"revision"`
	Text     string     `json:"text"`
	Summary  FsmSummary `json:"summary"`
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

// fsmManifest 在持有 opMu 时校验编辑目标。Markdown 可跨目标复用，引用只属于竞赛目标。
func (a *App) fsmManifest(target string) (*config.Manifest, error) {
	m, err := a.editorManifest(target)
	if err != nil {
		return nil, err
	}
	if m.Targets.Items[target].ResolvedVariant() != config.VariantCompetition {
		return nil, errors.New("Bench 目标不支持状态机，请切换到竞赛目标")
	}
	if err := config.CheckProjectPath(m.Root, filepath.Join("config", config.FsmDirectory)); err != nil {
		return nil, err
	}
	return m, nil
}

func fsmRelativePath(name string) string {
	return filepath.ToSlash(filepath.Join("config", config.FsmDirectory, name+config.FsmFileExtension))
}

func fsmPath(root, name string) (string, error) {
	if !fsmNamePattern.MatchString(name) {
		return "", errors.New(invalidFsmName)
	}
	if err := config.CheckProjectPath(root, fsmRelativePath(name)); err != nil {
		return "", err
	}
	return config.FsmFilePath(root, name), nil
}

// FsmFiles 将磁盘文件和当前目标的引用取并集，保留引用失效的条目供修复。
func (a *App) FsmFiles(target string) (FsmList, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	m, err := a.fsmManifest(target)
	if err != nil {
		return FsmList{}, err
	}
	doc, err := config.OpenDocumentFromManifest(m, target)
	if err != nil {
		return FsmList{}, err
	}
	cfg, err := doc.Config()
	if err != nil {
		return FsmList{}, err
	}
	names, err := config.FsmNames(m.Root)
	if err != nil {
		return FsmList{}, err
	}
	present := make(map[string]bool, len(names))
	for _, name := range names {
		present[name] = true
	}
	referenced := cfg.FsmNames()
	for _, name := range referenced {
		if !slices.Contains(names, name) && fsmNamePattern.MatchString(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	files := make([]FsmFileInfo, 0, len(names))
	for _, name := range names {
		files = append(files, FsmFileInfo{
			Name: name, Path: fsmRelativePath(name),
			Exists: present[name], Referenced: slices.Contains(referenced, name),
		})
	}
	return FsmList{Files: files, Mapping: a.editMapping(), Revision: doc.Revision()}, nil
}

// FsmCandidates 给配置页提供工程内的状态机名字。
func (a *App) FsmCandidates() ([]string, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	m, err := a.fsmManifest(a.editTarget)
	if err != nil {
		return nil, err
	}
	return config.FsmNames(m.Root)
}

func fsmRevision(source []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(source))
}

// FsmRead 保留磁盘字节的版本号，编辑器使用 LF 文本。
func (a *App) FsmRead(name string) (FsmFileView, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	m, err := a.fsmManifest(a.editTarget)
	if err != nil {
		return FsmFileView{}, err
	}
	path, err := fsmPath(m.Root, name)
	if err != nil {
		return FsmFileView{}, err
	}
	source, err := os.ReadFile(path)
	if err != nil {
		return FsmFileView{}, err
	}
	machine, parseErr := config.ParseFsm(path, name, source)
	return FsmFileView{
		Name: name, Path: fsmRelativePath(name), Revision: fsmRevision(source),
		Text:    strings.ReplaceAll(string(source), "\r\n", "\n"),
		Summary: summarizeFsm(name, machine, parseErr),
	}, nil
}

// FsmAnalyze 只解析不写盘：编辑器里的实时预览与摘要走这条路径。
func (a *App) FsmAnalyze(name, text string) FsmSummary {
	if !fsmNamePattern.MatchString(name) {
		return summarizeFsm(name, nil, errors.New(invalidFsmName))
	}
	machine, parseErr := config.ParseFsm(fsmRelativePath(name), name, []byte(text))
	return summarizeFsm(name, machine, parseErr)
}

// 只报告其他受影响目标，避免共享文件的一次保存改写多个目标的输出目录。
func (r *FsmResult) otherTargets(m *config.Manifest, cfg *config.Config, name string, markdownChanged bool) {
	for _, target := range m.TargetNames() {
		item := m.Targets.Items[target]
		if target == cfg.Target || item.ResolvedVariant() != config.VariantCompetition {
			continue
		}
		if sameConfigFile(filepath.Join(m.Root, filepath.FromSlash(item.Config)), cfg.Path) {
			if !markdownChanged || slices.Contains(cfg.FsmNames(), name) {
				r.AffectedTargets = append(r.AffectedTargets, target)
			}
			continue
		}
		if !markdownChanged {
			continue
		}
		other, err := loadTarget(m, target)
		if err != nil {
			r.Warnings = append(r.Warnings, fmt.Sprintf("无法核对目标 %s 的状态机引用：%v", target, err))
		} else if slices.Contains(other.FsmNames(), name) {
			r.AffectedTargets = append(r.AffectedTargets, target)
		}
	}
}

// 写入前校验整个目标。新建或修复的图已单独解析，磁盘上的旧图不能阻止修复。
func (r *FsmResult) ready(m *config.Manifest, cfg *config.Config, pendingName, confirmation string) *generationPlan {
	pendingRefs := 0
	for _, name := range cfg.FsmNames() {
		if name == pendingName {
			pendingRefs++
		}
	}
	for _, problem := range config.Validate(cfg) {
		if pendingName != "" && pendingRefs == 1 && problem.Path == "fsm."+pendingName {
			continue
		}
		r.Status, r.Message = "invalid", problem.Error()
		return nil
	}
	plan, err := checkGeneration(m, cfg, confirmation)
	if err != nil {
		r.Status, r.Message = "invalid", err.Error()
		return nil
	}
	r.Warnings = append(r.Warnings, plan.warnings...)
	if plan.confirmation != "" {
		r.Status, r.Confirmation = "confirm", plan.confirmation
		return nil
	}
	return plan
}

func (r *FsmResult) generate(plan *generationPlan, cfg *config.Config, wire bool) {
	generated, generateErr, wiringErr := plan.generateTarget(cfg, wire)
	r.Generated = generated.Files
	if generateErr != nil {
		r.GenerateError = generateErr.Error()
	}
	if wiringErr != nil {
		r.WiringError = wiringErr.Error()
	}
}

func fsmConflict() FsmResult {
	return FsmResult{Status: "conflict", Message: "工程、目标或文件已改变，请重新加载后再保存"}
}

// FsmSave 只在当前目标引用该文件时生成，不改动任何目标的引用列表。
func (a *App) FsmSave(target, mapping, name, revision, text, confirmation string) (FsmResult, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	m, err := a.fsmManifest(target)
	if err != nil {
		return FsmResult{}, err
	}
	if mapping != a.editMapping() || revision == "" {
		return fsmConflict(), nil
	}
	path, err := fsmPath(m.Root, name)
	if err != nil {
		return FsmResult{}, err
	}
	data := []byte(strings.ReplaceAll(text, "\r\n", "\n"))
	if _, err := config.ParseFsm(path, name, data); err != nil {
		return FsmResult{Status: "invalid", Message: err.Error()}, nil
	}
	cfg, err := config.LoadFromManifest(m, target)
	if err != nil {
		return FsmResult{}, err
	}
	result := FsmResult{}
	result.otherTargets(m, cfg, name, true)
	var plan *generationPlan
	if slices.Contains(cfg.FsmNames(), name) {
		plan = result.ready(m, cfg, name, confirmation)
		if plan == nil {
			return result, nil
		}
	}
	source, err := os.ReadFile(path)
	if os.IsNotExist(err) || err == nil && fsmRevision(source) != revision {
		return fsmConflict(), nil
	}
	if err != nil {
		return FsmResult{}, err
	}
	if bytes.Contains(source, []byte("\r\n")) {
		data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
	}
	if !bytes.Equal(data, source) {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return FsmResult{}, err
		}
	}
	result.Status = "saved"
	if plan != nil {
		result.generate(plan, cfg, false)
	}
	return result, nil
}

// FsmCreate 新建共享文件，并只在当前编辑目标登记引用。
func (a *App) FsmCreate(target, mapping, name, revision, confirmation string) (FsmResult, error) {
	if name == "robots" {
		return FsmResult{Status: "invalid", Message: "robots 与状态机聚合头 fsm_robots_generated.hpp 冲突，请使用其他名称"}, nil
	}
	return a.changeFsmReference(target, mapping, name, revision, confirmation, true, true)
}

// FsmSetReferenced 只增删目标 YAML 中的引用，头文件清理交给生成器。
func (a *App) FsmSetReferenced(target, mapping, name, revision string, referenced bool, confirmation string) (FsmResult, error) {
	return a.changeFsmReference(target, mapping, name, revision, confirmation, referenced, false)
}

func (a *App) changeFsmReference(target, mapping, name, revision, confirmation string, referenced, create bool) (FsmResult, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	m, err := a.fsmManifest(target)
	if err != nil {
		return FsmResult{}, err
	}
	if mapping != a.editMapping() {
		return fsmConflict(), nil
	}
	path, err := fsmPath(m.Root, name)
	if err != nil {
		return FsmResult{}, err
	}
	doc, err := config.OpenDocumentFromManifest(m, target)
	if err != nil {
		return FsmResult{}, err
	}
	if revision != doc.Revision() {
		return fsmConflict(), nil
	}
	cfg, err := doc.Config()
	if err != nil {
		return FsmResult{}, err
	}
	names := cfg.FsmNames()
	changed := slices.Contains(names, name) != referenced
	if !changed && !create {
		return FsmResult{Status: "saved", Message: "引用未变化"}, nil
	}
	if create {
		if _, err := os.Lstat(path); err == nil {
			return FsmResult{Status: "conflict", Message: "状态机文件已存在：" + fsmRelativePath(name)}, nil
		} else if !os.IsNotExist(err) {
			return FsmResult{}, err
		}
		if _, err := config.ParseFsm(path, name, []byte(fsmTemplate(name))); err != nil {
			return FsmResult{}, err
		}
	}
	if changed {
		if raw, ok := cfg.Values.Get("fsm"); ok {
			if items, valid := raw.([]any); !valid || len(items) != len(names) {
				return FsmResult{Status: "invalid", Message: "fsm 不是有效的名字列表，请先修复 YAML"}, nil
			}
		}
		next := slices.Clone(names)
		if referenced {
			next = append(next, name)
		} else {
			next = slices.DeleteFunc(next, func(n string) bool { return n == name })
			if problems := checkRemovedFsm(m, names, next); len(problems) > 0 {
				return FsmResult{Status: "invalid", Message: problems[0].Message}, nil
			}
		}
		if err := doc.Set(next, "fsm"); err != nil {
			return FsmResult{}, err
		}
		cfg, err = doc.Config()
		if err != nil {
			return FsmResult{}, err
		}
	}
	pendingName := ""
	if create {
		pendingName = name
	}
	result := FsmResult{}
	result.otherTargets(m, cfg, name, create)
	plan := result.ready(m, cfg, pendingName, confirmation)
	if plan == nil {
		return result, nil
	}
	if create {
		if err := createFsmFile(path, name); err != nil {
			if os.IsExist(err) {
				return fsmConflict(), nil
			}
			return FsmResult{}, err
		}
	}
	if changed {
		if _, err := doc.Save(revision); err != nil {
			// 只回收本次独占创建且内容未变的文件。
			if create {
				if data, readErr := os.ReadFile(path); readErr == nil && string(data) == fsmTemplate(name) {
					if removeErr := os.Remove(path); removeErr != nil {
						return FsmResult{}, errors.Join(err, removeErr)
					}
				}
			}
			if errors.Is(err, config.ErrConflict) {
				return fsmConflict(), nil
			}
			return FsmResult{}, err
		}
	}
	result.Status = "saved"
	result.generate(plan, cfg, true)
	if changed {
		if err := a.refreshDebugLocked(m, target); err != nil {
			result.Warnings = append(result.Warnings, "刷新调试配置失败："+err.Error())
		}
	}
	return result, nil
}

func createFsmFile(path, name string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(fsmTemplate(name))
	if err := errors.Join(err, f.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// 仅匹配用户源码的 include 指令。动作类里的契约注释和各目标生成的聚合头都不算引用。
var fsmInclude = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*include[ \t]*["<](?:[^">\r\n]*[/\\])?fsm_([a-z][a-z0-9_]*)_generated\.hpp[">]`)

func checkRemovedFsm(m *config.Manifest, before, after []string) []config.Error {
	var removed []string
	for _, name := range before {
		if !slices.Contains(after, name) {
			removed = append(removed, name)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	var problems []config.Error
	appDir := filepath.Join(m.Root, "app")
	err := filepath.WalkDir(appDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == appDir && os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if entry.IsDir() {
			for _, item := range m.Targets.Items {
				if path == filepath.Join(m.Root, filepath.FromSlash(item.GeneratedDir)) {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		switch filepath.Ext(path) {
		case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp", ".hxx", ".hh", ".inl":
		default:
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, match := range fsmInclude.FindAllSubmatch(source, -1) {
			name := string(match[1])
			if slices.Contains(removed, name) {
				rel, err := filepath.Rel(m.Root, path)
				if err != nil {
					return err
				}
				problems = append(problems, config.Error{
					Path:    "fsm." + name,
					Message: filepath.ToSlash(rel) + " 还在引用 fsm_" + name + "_generated.hpp，请先修改源码再取消引用",
				})
			}
		}
		return nil
	})
	if err != nil {
		problems = append(problems, config.Error{Path: "fsm", Message: "无法检查应用源码引用：" + err.Error()})
	}
	return problems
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

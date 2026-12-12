package main

import (
	"errors"
	"slices"

	"egaforge/studio/internal/config"
)

// ConfigDocumentSnapshot 是配置页打开文档时的快照。
type ConfigDocumentSnapshot struct {
	Mapping    string         `json:"mapping"`
	Path       string         `json:"path"`
	Target     string         `json:"target"`
	Revision   string         `json:"revision"`
	Text       string         `json:"text"`
	Tree       *config.Node   `json:"tree"`
	Problems   []config.Error `json:"problems"`
	ParseError string         `json:"parseError"`
}

// ConfigPreview 是「应用一批编辑之后会变成什么样」，不写盘。
type ConfigPreview struct {
	Text       string         `json:"text"`
	Changed    bool           `json:"changed"`
	Problems   []config.Error `json:"problems"`
	ParseError string         `json:"parseError"`
}

// ConfigSaveResult 是保存结果。校验不通过和版本冲突都不算调用失败，
// 界面需要拿到正文和问题清单来展示，因此用 Status 区分。
type ConfigSaveResult struct {
	Status        string         `json:"status"` // saved | invalid | conflict | confirm
	Revision      string         `json:"revision"`
	Text          string         `json:"text"`
	Problems      []config.Error `json:"problems"`
	ParseError    string         `json:"parseError"`
	Generated     []string       `json:"generated"`
	Scaffolded    []string       `json:"scaffolded"`
	Removed       []string       `json:"removed"`
	GenerateError string         `json:"generateError"`
	WiringError   string         `json:"wiringError"`
	ReloadError   string         `json:"reloadError"`
	Warnings      []string       `json:"warnings"`
	Confirmation  string         `json:"confirmation"`
}

// 调用方持有 opMu。每次使用同一份清单读取文档并核对后续操作的路径。
func (a *App) openConfigDocument(target string) (*config.Manifest, *config.Document, error) {
	m, err := a.editorManifest(target)
	if err != nil {
		return nil, nil, err
	}
	doc, err := config.OpenDocumentFromManifest(m, target)
	return m, doc, err
}

// ConfigDocument 读取目标配置，返回原文、revision、节点树和校验问题。
func (a *App) ConfigDocument(target string) (ConfigDocumentSnapshot, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	_, doc, err := a.openConfigDocument(target)
	if err != nil {
		return ConfigDocumentSnapshot{}, err
	}
	tree, err := doc.Tree()
	if err != nil {
		return ConfigDocumentSnapshot{}, err
	}
	snapshot := ConfigDocumentSnapshot{
		Mapping:  a.editMapping(),
		Path:     doc.Path(),
		Target:   doc.Target(),
		Revision: doc.Revision(),
		Text:     doc.Original(),
		Tree:     tree,
	}
	if cfg, err := doc.Config(); err != nil {
		snapshot.ParseError = err.Error()
	} else {
		snapshot.Problems = editorProblems(cfg)
	}
	return snapshot, nil
}

func editorProblems(cfg *config.Config) []config.Error {
	problems := config.Validate(cfg)
	if cfg.IsBench() && len(cfg.FsmNames()) > 0 {
		problems = append(problems, config.Error{Path: "fsm", Message: "仅竞赛目标可引用状态机"})
	}
	return problems
}

// previewEdits 让预览和保存共用同一套节点合并、校验与移除保护。
func previewEdits(m *config.Manifest, doc *config.Document, edits []config.Edit) (ConfigPreview, *config.Config, bool) {
	var preview ConfigPreview
	before, err := doc.Config()
	if err != nil {
		preview.ParseError = err.Error()
		return preview, nil, false
	}
	if err := doc.Apply(edits); err != nil {
		preview.ParseError = err.Error()
		return preview, nil, false
	}
	preview.Text, err = doc.Text()
	if err != nil {
		preview.ParseError = err.Error()
		return preview, nil, false
	}
	preview.Changed = preview.Text != doc.Original()
	cfg, err := doc.Config()
	if err != nil {
		preview.ParseError = err.Error()
		return preview, nil, false
	}
	preview.Problems = editorProblems(cfg)
	oldNames, newNames := before.FsmNames(), cfg.FsmNames()
	changed := !cfg.IsBench() && !slices.Equal(oldNames, newNames)
	if changed {
		preview.Problems = append(preview.Problems, checkRemovedFsm(m, oldNames, newNames)...)
	}
	// 已有引用也可能尚未接线，例如首次生成或上次接线失败后重试。
	return preview, cfg, changed || !cfg.IsBench() && len(newNames) > 0
}

// PreviewConfig 应用一批编辑并返回渲染结果与校验问题，不写盘。
func (a *App) PreviewConfig(target, mapping string, edits []config.Edit) (ConfigPreview, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if mapping == "" || mapping != a.editMapping() {
		return ConfigPreview{}, errors.New("目标映射已变更，请重新加载配置")
	}
	m, doc, err := a.openConfigDocument(target)
	if err != nil {
		return ConfigPreview{}, err
	}
	preview, _, _ := previewEdits(m, doc, edits)
	return preview, nil
}

// SaveConfig 保存当前目标。写入成功后，生成、接线和会话重载分别报告结果。
func (a *App) SaveConfig(target, mapping, revision string, edits []config.Edit, confirmation string) (ConfigSaveResult, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	result := ConfigSaveResult{Status: "invalid"}
	if mapping == "" || mapping != a.editMapping() {
		result.ParseError = "目标映射已变更，请重新加载配置"
		return result, nil
	}
	m, doc, err := a.openConfigDocument(target)
	if err != nil {
		return result, err
	}
	if err := config.CheckGeneratedDir(m, m.Targets.Items[target]); err != nil {
		result.Problems = []config.Error{{Path: "generated_dir", Message: err.Error()}}
		return result, nil
	}
	preview, cfg, wire := previewEdits(m, doc, edits)
	result.Text, result.ParseError, result.Problems = preview.Text, preview.ParseError, preview.Problems
	if result.ParseError != "" || len(result.Problems) > 0 {
		return result, nil
	}
	if revision == "" || revision != doc.Revision() {
		result.Status = "conflict"
		return result, nil
	}
	plan, err := checkGeneration(m, cfg, confirmation)
	if err != nil {
		result.ParseError = err.Error()
		return result, nil
	}
	result.Warnings, result.Confirmation = plan.warnings, plan.confirmation
	if result.Confirmation != "" {
		result.Status = "confirm"
		return result, nil
	}
	latest, err := doc.Save(revision)
	if errors.Is(err, config.ErrConflict) {
		result.Status = "conflict"
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Status, result.Revision = "saved", latest
	generated, generateErr, wiringErr := plan.generateTarget(cfg, wire)
	result.Generated, result.Scaffolded, result.Removed = generated.Files, generated.Scaffolded, generated.Removed
	if generateErr != nil {
		result.GenerateError = generateErr.Error()
	}
	if wiringErr != nil {
		result.WiringError = wiringErr.Error()
	}
	if err := a.refreshDebugLocked(m, target); err != nil {
		result.ReloadError = err.Error()
	}
	return result, nil
}

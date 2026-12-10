package main

import (
	"errors"

	"egaforge/studio/internal/config"
)

// ConfigDocumentSnapshot 是配置页打开文档时的快照。
type ConfigDocumentSnapshot struct {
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
	Status        string         `json:"status"` // saved | invalid | conflict
	Revision      string         `json:"revision"`
	Text          string         `json:"text"`
	Problems      []config.Error `json:"problems"`
	ParseError    string         `json:"parseError"`
	Generated     []string       `json:"generated"`
	Scaffolded    []string       `json:"scaffolded"`
	Removed       []string       `json:"removed"`
	GenerateError string         `json:"generateError"`
}

// projectRoot 返回项目根目录；启动时没定位到就再找一次。
func (a *App) projectRoot() (string, error) {
	if a.root != "" {
		return a.root, nil
	}
	root, err := locateProject()
	if err != nil {
		return "", err
	}
	a.root = root
	return root, nil
}

// openConfigDocument 打开目标配置文件；每次调用都重新读盘，界面拿到的
// revision 因此始终对应磁盘上的字节。
func (a *App) openConfigDocument(target string) (*config.Document, error) {
	if target != "robot" && target != "test" {
		return nil, errors.New("目标必须是 robot 或 test")
	}
	root, err := a.projectRoot()
	if err != nil {
		return nil, err
	}
	return config.OpenDocument(root, target)
}

// ConfigDocument 读取目标配置，返回原文、revision、节点树和校验问题。
func (a *App) ConfigDocument(target string) (ConfigDocumentSnapshot, error) {
	document, err := a.openConfigDocument(target)
	if err != nil {
		return ConfigDocumentSnapshot{}, err
	}
	tree, err := document.Tree()
	if err != nil {
		return ConfigDocumentSnapshot{}, err
	}
	snapshot := ConfigDocumentSnapshot{
		Path:     document.Path(),
		Target:   document.Target(),
		Revision: document.Revision(),
		Text:     document.Original(),
		Tree:     tree,
	}
	problems, checkErr := document.Check()
	if checkErr != nil {
		snapshot.ParseError = checkErr.Error()
	} else {
		snapshot.Problems = problems
	}
	return snapshot, nil
}

// PreviewConfig 应用一批编辑并返回渲染结果与校验问题，不写盘。
func (a *App) PreviewConfig(target string, edits []config.Edit) (ConfigPreview, error) {
	document, err := a.openConfigDocument(target)
	if err != nil {
		return ConfigPreview{}, err
	}
	preview := ConfigPreview{}
	if applyErr := document.Apply(edits); applyErr != nil {
		preview.ParseError = applyErr.Error()
		return preview, nil
	}
	text, err := document.Text()
	if err != nil {
		preview.ParseError = err.Error()
		return preview, nil
	}
	preview.Text = text
	preview.Changed = text != document.Original()
	problems, checkErr := document.Check()
	if checkErr != nil {
		preview.ParseError = checkErr.Error()
	} else {
		preview.Problems = problems
	}
	return preview, nil
}

// SaveConfig 校验通过后写盘并重新生成目标文件。
//
// 校验不通过时返回 Status=invalid，不写盘；磁盘上的内容在打开之后变过时返回
// Status=conflict，也不写盘——界面据此提示用户重新加载。
func (a *App) SaveConfig(target, revision string, edits []config.Edit) (ConfigSaveResult, error) {
	document, err := a.openConfigDocument(target)
	if err != nil {
		return ConfigSaveResult{}, err
	}
	result := ConfigSaveResult{Status: "invalid"}
	if applyErr := document.Apply(edits); applyErr != nil {
		result.ParseError = applyErr.Error()
		return result, nil
	}
	text, err := document.Text()
	if err != nil {
		result.ParseError = err.Error()
		return result, nil
	}
	result.Text = text
	problems, checkErr := document.Check()
	if checkErr != nil {
		result.ParseError = checkErr.Error()
		return result, nil
	}
	if len(problems) > 0 {
		result.Problems = problems
		return result, nil
	}
	// 被移出引用的状态机如果还被 app 代码 include，保存要挡住：生成器会删掉
	// 对应的头文件，不先改代码的话固件就编译不过了。
	root, rootErr := a.projectRoot()
	beforeNames := []string{}
	afterNames := []string{}
	if rootErr == nil {
		if before, loadErr := config.Load(root, target); loadErr == nil {
			beforeNames = before.FsmNames()
			if parsed, parseErr := config.Parse(root, document.Path(), target, []byte(text)); parseErr == nil {
				afterNames = parsed.FsmNames()
				removed := checkRemovedFsm(root, beforeNames, afterNames)
				if len(removed) > 0 {
					result.Problems = removed
					return result, nil
				}
			}
		}
	}
	latest, err := document.Save(revision)
	if errors.Is(err, config.ErrConflict) {
		result.Status = "conflict"
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Status = "saved"
	result.Revision = latest
	if loaded, loadErr := config.Load(root, target); loadErr != nil {
		result.GenerateError = loadErr.Error()
	} else if generated, generateErr := config.Generate(loaded, true); generateErr != nil {
		result.GenerateError = generateErr.Error()
	} else {
		result.Generated = generated.Files
		result.Scaffolded = generated.Scaffolded
		result.Removed = generated.Removed
	}
	// 引用变了就同步应用侧的接线：接线是固定的三行，缺哪行补哪行。
	if rootErr == nil && target == "robot" && !sameFsmNames(beforeNames, afterNames) {
		if wiringErr := syncFsmWiring(root); wiringErr != nil {
			result.GenerateError = "接线失败：" + wiringErr.Error()
		}
	}
	// 界面连的是 robot 目标，改 robot 之后要让会话用上新配置。
	if target == "robot" {
		if reloadErr := a.Reload(); reloadErr != nil && result.GenerateError == "" {
			result.GenerateError = reloadErr.Error()
		}
	}
	return result, nil
}

// sameFsmNames 比较两个状态机引用列表是否一样。
func sameFsmNames(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

package config

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// Node 是保留键顺序、标量原文和注释的 YAML 节点视图，供界面渲染表单。
//
// 标量只给原文（Value）和类型（Tag），不转成 JSON 数字：界面原样显示 0x200，
// 用户没改就不产生编辑，改的时候再按 Tag 转成对应 JSON 类型。
type Node struct {
	Kind    string      `json:"kind"`              // map | seq | scalar
	Value   string      `json:"value,omitempty"`   // 标量原文
	Tag     string      `json:"tag,omitempty"`     // !!str / !!int / !!float / !!bool / !!null
	Comment string      `json:"comment,omitempty"` // 紧贴该键的注释（去掉 #）
	Entries []NodeEntry `json:"entries,omitempty"` // map 的键值对，按文件顺序
	Items   []*Node     `json:"items,omitempty"`   // seq 的元素
}

// NodeEntry 是映射中的一对键值。
type NodeEntry struct {
	Key   string `json:"key"`
	Value *Node  `json:"value"`
}

// Tree 返回当前文档的节点视图。
func (d *Document) Tree() (*Node, error) {
	if d.document == nil || len(d.document.Content) == 0 {
		return nil, &ConfigError{Message: "配置文档为空"}
	}
	return nodeView(d.document.Content[0]), nil
}

func nodeView(node *yaml.Node) *Node {
	if node == nil {
		return nil
	}
	switch node.Kind {
	case yaml.MappingNode:
		view := &Node{Kind: "map", Entries: make([]NodeEntry, 0, len(node.Content)/2)}
		for index := 0; index+1 < len(node.Content); index += 2 {
			key := node.Content[index]
			view.Entries = append(view.Entries, NodeEntry{Key: key.Value, Value: nodeView(node.Content[index+1])})
		}
		return view
	case yaml.SequenceNode:
		view := &Node{Kind: "seq", Items: make([]*Node, 0, len(node.Content))}
		for _, item := range node.Content {
			view.Items = append(view.Items, nodeView(item))
		}
		return view
	case yaml.AliasNode:
		return nodeView(node.Alias)
	default:
		return &Node{Kind: "scalar", Value: node.Value, Tag: node.Tag, Comment: commentOf(node)}
	}
}

// commentOf 返回紧贴节点的注释；键的注释挂在键节点上，标量的行尾注释也要带上。
func commentOf(node *yaml.Node) string {
	for _, raw := range []string{node.HeadComment, node.LineComment} {
		if text := cleanComment(raw); text != "" {
			return text
		}
	}
	return ""
}

func cleanComment(raw string) string {
	lines := strings.Split(raw, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "#"))
		if line != "" {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, " ")
}

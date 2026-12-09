// Package config 负责 YAML 项目配置的加载、校验与代码生成。
//
// 兼容性要求：本包必须与旧 TypeScript 版（已随 _tools/host 删除）config/ 的行为一致。
// 注意 JavaScript 对象的键顺序是插入顺序，Go 的 map 不是——因此这里用
// 保留文档顺序的 Map 表示 YAML 映射，生成文件的字段顺序才可能与基线逐字节相同。
package config

import (
	"fmt"
	"math"

	"gopkg.in/yaml.v3"
)

// Map 是保留文档顺序的 YAML 映射。
type Map struct {
	keys   []string
	values map[string]any
}

// Decode 把 YAML 文本解析为保留顺序的结构：
// 映射 → *Map，序列 → []any，标量 → string/int64/float64/bool/nil。
func Decode(source []byte) (any, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(source, &document); err != nil {
		return nil, err
	}
	if document.Kind == 0 && len(document.Content) == 0 {
		return nil, nil
	}
	return decodeNode(&document)
}

func decodeNode(node *yaml.Node) (any, error) {
	if node == nil {
		return nil, nil
	}
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			return nil, nil
		}
		return decodeNode(node.Content[0])
	case yaml.AliasNode:
		return decodeNode(node.Alias)
	case yaml.MappingNode:
		result := &Map{values: make(map[string]any, len(node.Content)/2)}
		for index := 0; index+1 < len(node.Content); index += 2 {
			keyNode := node.Content[index]
			if keyNode.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("第 %d 行：映射键必须是标量", keyNode.Line)
			}
			key := keyNode.Value
			if _, exists := result.values[key]; exists {
				return nil, fmt.Errorf("第 %d 行：映射键重复 %q", keyNode.Line, key)
			}
			value, err := decodeNode(node.Content[index+1])
			if err != nil {
				return nil, err
			}
			result.keys = append(result.keys, key)
			result.values[key] = value
		}
		return result, nil
	case yaml.SequenceNode:
		result := make([]any, 0, len(node.Content))
		for _, child := range node.Content {
			value, err := decodeNode(child)
			if err != nil {
				return nil, err
			}
			result = append(result, value)
		}
		return result, nil
	case yaml.ScalarNode:
		var plain any
		if err := node.Decode(&plain); err != nil {
			return node.Value, nil
		}
		switch typed := plain.(type) {
		case int:
			return int64(typed), nil
		case int64:
			return typed, nil
		case uint64:
			if typed > math.MaxInt64 {
				return nil, fmt.Errorf("第 %d 行：整数 %d 超出 int64 范围", node.Line, typed)
			}
			return int64(typed), nil
		case float64:
			return typed, nil
		case bool:
			return typed, nil
		case string:
			return typed, nil
		case nil:
			return nil, nil
		default:
			return node.Value, nil
		}
	default:
		return nil, fmt.Errorf("第 %d 行：不支持的 YAML 节点", node.Line)
	}
}

// Keys 返回映射键的文档顺序；nil 映射返回空切片。
func (m *Map) Keys() []string {
	if m == nil {
		return nil
	}
	return m.keys
}

// Len 返回映射的键数量。
func (m *Map) Len() int {
	if m == nil {
		return 0
	}
	return len(m.keys)
}

// Get 读取一个键。
func (m *Map) Get(key string) (any, bool) {
	if m == nil {
		return nil, false
	}
	value, exists := m.values[key]
	return value, exists
}

// Has 判断键是否存在。
func (m *Map) Has(key string) bool {
	if m == nil {
		return false
	}
	_, exists := m.values[key]
	return exists
}

// Entries 按文档顺序返回键值对。
func (m *Map) Entries() []Entry {
	if m == nil {
		return nil
	}
	entries := make([]Entry, 0, len(m.keys))
	for _, key := range m.keys {
		entries = append(entries, Entry{Key: key, Value: m.values[key]})
	}
	return entries
}

// Entry 是映射中的一对键值。
type Entry struct {
	Key   string
	Value any
}

// object 把值解释为映射；不是映射时返回 nil。
func object(value any) *Map {
	mapping, _ := value.(*Map)
	return mapping
}

// sequence 把值解释为序列；不是序列时返回 nil。
func sequence(value any) []any {
	items, _ := value.([]any)
	return items
}

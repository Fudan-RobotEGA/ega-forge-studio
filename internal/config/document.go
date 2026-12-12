package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrConflict 表示文件在打开之后被外部修改过，继续保存会覆盖别人的改动。
var ErrConflict = errors.New("配置文件已被外部修改，请重新加载后再保存")

// documentKeyLine 匹配顶层键，用来在编码后恢复文件里「顶层项之间空一行」的排版。
var documentKeyLine = regexp.MustCompile(`^[A-Za-z0-9_.-]+:`)

// Document 是一份可编辑的 YAML 配置文档。
//
// 编辑只落在 yaml 节点树上，整篇重新编码后与原文对比：节点内容语义没变就
// 原样保留（0x200 这类十六进制写法不会被改写成 512），顶层项之间补回空行，
// 行尾按原文件是 CRLF 还是 LF 还原。目标是「没改的字节一个都不动」。
type Document struct {
	manifest     *Manifest
	root         string
	path         string
	target       string
	variant      string
	generatedDir string
	source       string // 磁盘内容，已把 CRLF 归一成 LF
	revision     string // 磁盘内容的 sha256
	crlf         bool
	document     *yaml.Node // DocumentNode
}

// Edit 是作用在文档上的一条修改。
//
// Path 是 YAML 键路径（例如 ["devices","wheels","tx_id"]）；Value 是 JSON
// 形式的新值，缺省或 null 表示删除该键。JSON 是 YAML 的子集，因此映射的键
// 顺序由 JSON 文本顺序决定，前端只要按想要的文件顺序序列化即可。
type Edit struct {
	Path  []string        `json:"path"`
	Value json.RawMessage `json:"value,omitempty"`
}

// OpenDocument 根据项目根目录的 egaproject.toml 打开目标配置。
func OpenDocument(root, target string) (*Document, error) {
	manifest, err := LoadManifest(root)
	if err != nil {
		return nil, err
	}
	return OpenDocumentFromManifest(manifest, target)
}

// OpenDocumentFromManifest 使用已经核对过的清单，避免编辑期间再次解析目标映射。
func OpenDocumentFromManifest(manifest *Manifest, target string) (*Document, error) {
	if manifest == nil {
		return nil, &ConfigError{Message: "项目清单未加载"}
	}
	if target == "" {
		target = manifest.Targets.Default
	}
	item, err := manifest.Target(target)
	if err != nil {
		return nil, err
	}
	root := manifest.Root
	filePath := filepath.Join(root, filepath.FromSlash(item.Config))
	doc, err := OpenDocumentFile(root, target, filePath)
	if err != nil {
		return nil, err
	}
	doc.manifest = manifest
	doc.variant = item.ResolvedVariant()
	doc.generatedDir = filepath.Join(root, filepath.FromSlash(item.GeneratedDir))
	return doc, nil
}

// OpenDocumentFile 打开指定路径的配置文档。
func OpenDocumentFile(root, target, filePath string) (*Document, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, &ConfigError{Message: "读取配置文件失败: " + filePath}
	}
	return ParseDocument(root, target, filePath, raw)
}

// ParseDocument 从已读取的字节构造文档。
func ParseDocument(root, target, filePath string, raw []byte) (*Document, error) {
	var document yaml.Node
	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	if err := yaml.Unmarshal([]byte(normalized), &document); err != nil {
		return nil, &ConfigError{Message: "YAML 配置格式错误: " + filePath + "\n" + err.Error()}
	}
	return &Document{
		root:     root,
		path:     filePath,
		target:   target,
		source:   normalized,
		revision: hashBytes(raw),
		crlf:     bytes.Contains(raw, []byte("\r\n")),
		document: &document,
	}, nil
}

// Path 返回配置文件路径。
func (d *Document) Path() string { return d.path }

// Target 返回目标名称。
func (d *Document) Target() string { return d.target }

// Revision 返回磁盘内容的版本号（sha256 十六进制）。
func (d *Document) Revision() string { return d.revision }

// Original 返回打开时的文本（LF 行尾），供前端做 diff 基线。
func (d *Document) Original() string { return d.source }

// Text 返回当前编辑结果编码后的文本（LF 行尾）。
func (d *Document) Text() (string, error) {
	return d.render()
}

// Apply 依次应用一批修改。
func (d *Document) Apply(edits []Edit) error {
	for _, edit := range edits {
		if err := d.apply(edit); err != nil {
			return err
		}
	}
	return nil
}

// Set 设置一个值；value 会被序列化成 JSON 再按 YAML 解析。
func (d *Document) Set(value any, path ...string) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return &ConfigError{Message: "编辑值无法序列化: " + err.Error()}
	}
	return d.apply(Edit{Path: path, Value: raw})
}

// Config 返回带目标变体和生成目录的当前编辑结果，不读取或修改磁盘。
func (d *Document) Config() (*Config, error) {
	text, err := d.render()
	if err != nil {
		return nil, err
	}
	parsed, err := Parse(d.root, d.path, d.target, []byte(text))
	if err != nil {
		return nil, err
	}
	parsed.manifest = d.manifest
	parsed.Variant = d.variant
	parsed.GeneratedDir = d.generatedDir
	return parsed, nil
}

// Check 解析当前文本并返回校验问题；YAML 语法错误按 error 返回。
func (d *Document) Check() ([]Error, error) {
	parsed, err := d.Config()
	if err != nil {
		return nil, err
	}
	return Validate(parsed), nil
}

// Save 把当前文本写回磁盘；expectedRevision 与磁盘上的版本不一致时返回
// ErrConflict，不写任何字节。返回保存后的新版本号。
func (d *Document) Save(expectedRevision string) (string, error) {
	text, err := d.render()
	if err != nil {
		return "", err
	}
	onDisk, readErr := os.ReadFile(d.path)
	if readErr != nil {
		return "", &ConfigError{Message: "读取配置文件失败: " + d.path}
	}
	current := hashBytes(onDisk)
	if expectedRevision != "" && current != expectedRevision {
		return "", ErrConflict
	}
	// 仅重新生成当前目标时仍检查版本，但不改写 YAML 和修改时间。
	if text == d.source && current == d.revision {
		return d.revision, nil
	}
	data := []byte(text)
	if d.crlf {
		data = []byte(strings.ReplaceAll(text, "\n", "\r\n"))
	}
	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(d.path); statErr == nil {
		mode = info.Mode().Perm()
	}
	if writeErr := os.WriteFile(d.path, data, mode); writeErr != nil {
		return "", &ConfigError{Message: "写入配置文件失败: " + writeErr.Error()}
	}
	d.source = text
	d.revision = hashBytes(data)
	return d.revision, nil
}

func (d *Document) apply(edit Edit) error {
	if len(edit.Path) == 0 {
		return &ConfigError{Message: "编辑路径不能为空"}
	}
	value, remove, err := decodeEditValue(edit.Value)
	if err != nil {
		return err
	}
	parent := d.rootMapping()
	if parent == nil {
		return &ConfigError{Message: "配置根节点必须是对象: " + d.path}
	}
	for _, key := range edit.Path[:len(edit.Path)-1] {
		next := childMapping(parent, key)
		if next == nil {
			return &ConfigError{Message: "配置中没有 " + strings.Join(edit.Path, ".")}
		}
		parent = next
	}
	last := edit.Path[len(edit.Path)-1]
	existing := findValue(parent, last)
	if remove {
		if existing != nil {
			removeKey(parent, last)
		}
		return nil
	}
	if existing == nil {
		prepareNewNode(value, last)
		parent.Content = append(parent.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: last}, value)
		// 空映射写成 {} 更贴近手写风格，非空时列表/映射都回到块样式。
		parent.Style = 0
		return nil
	}
	mergeNode(existing, value, last)
	return nil
}

func (d *Document) rootMapping() *yaml.Node {
	if d.document == nil || len(d.document.Content) == 0 {
		return nil
	}
	node := d.document.Content[0]
	if node.Kind != yaml.MappingNode {
		return nil
	}
	return node
}

func (d *Document) render() (string, error) {
	if d.document == nil {
		return "", &ConfigError{Message: "配置文档为空"}
	}
	original, originalErr := Decode([]byte(d.source))
	edited, editedErr := decodeNode(d.document)
	if originalErr == nil && editedErr == nil && reflect.DeepEqual(original, edited) {
		return d.source, nil
	}
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(d.document); err != nil {
		return "", &ConfigError{Message: "编码 YAML 失败: " + err.Error()}
	}
	if err := encoder.Close(); err != nil {
		return "", &ConfigError{Message: "编码 YAML 失败: " + err.Error()}
	}
	rendered := normalizeDocumentText(buffer.String())
	if originalErr == nil && editedErr == nil {
		rendered = preserveSections(d.source, rendered, object(original), object(edited))
	}
	return rendered, nil
}

// yaml.v3 会重排整篇文档的缩进和行内映射。按顶层键划分区段，复用未编辑
// 分区及原有的分隔空行、注释。非普通块映射或拼接后语义不同则保留编码结果。
func preserveSections(source, rendered string, before, after *Map) string {
	type section struct{ prefix, body string }
	split := func(text string, values *Map) map[string]section {
		parts := make(map[string]section)
		lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
		end := len(lines)
		for i := end - 1; i >= 0; i-- {
			key := strings.TrimSuffix(documentKeyLine.FindString(lines[i]), ":")
			if key == "" {
				continue
			}
			if _, ok := values.Get(key); !ok {
				return nil
			}
			start := i
			for start > 0 && (lines[start-1] == "" || strings.HasPrefix(lines[start-1], "#")) {
				start--
			}
			var prefix string
			if start < i {
				prefix = strings.Join(lines[start:i], "\n") + "\n"
			}
			parts[key] = section{prefix, strings.Join(lines[i:end], "\n")}
			end = start
		}
		if end != 0 || len(parts) != values.Len() {
			return nil
		}
		return parts
	}
	old, next := split(source, before), split(rendered, after)
	if old == nil || next == nil {
		return rendered
	}
	out := make([]string, 0, after.Len())
	for _, key := range after.Keys() {
		part := next[key]
		if previous, ok := old[key]; ok {
			part.prefix = previous.prefix
			if equalValue(mustGet(before, key), mustGet(after, key)) {
				part.body = previous.body
			}
		}
		out = append(out, part.prefix+part.body)
	}
	text := strings.Join(out, "\n")
	if strings.HasSuffix(source, "\n") {
		text += "\n"
	}
	if check, err := Decode([]byte(text)); err != nil || !reflect.DeepEqual(check, after) {
		return rendered
	}
	return text
}

// normalizeDocumentText 恢复 yaml.v3 编码时丢掉的排版：顶层项之间空一行。
func normalizeDocumentText(text string) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	out := make([]string, 0, len(lines)+16)
	for _, line := range lines {
		isComment := strings.HasPrefix(line, "#")
		isKey := documentKeyLine.MatchString(line)
		if isComment || isKey {
			if len(out) > 0 && out[len(out)-1] != "" {
				// 紧跟在注释后的顶层键属于该注释；连续的注释行属于同一段，
				// 段内不插空行。
				if !strings.HasPrefix(out[len(out)-1], "#") {
					out = append(out, "")
				}
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n") + "\n"
}

// decodeEditValue 把 JSON 值解析成 yaml 节点；返回 remove 表示删除。
func decodeEditValue(raw json.RawMessage) (node *yaml.Node, remove bool, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil, true, nil
	}
	var document yaml.Node
	if unmarshalErr := yaml.Unmarshal([]byte(trimmed), &document); unmarshalErr != nil {
		return nil, false, &ConfigError{Message: "编辑值不是合法 JSON: " + unmarshalErr.Error()}
	}
	if len(document.Content) == 0 {
		return nil, true, nil
	}
	node = document.Content[0]
	stripQuotedStyle(node)
	return node, false, nil
}

// stripQuotedStyle 去掉 JSON 字符串带来的引号样式，让 YAML 输出保持朴素写法。
func stripQuotedStyle(node *yaml.Node) {
	if node == nil {
		return
	}
	if node.Kind == yaml.ScalarNode && (node.Style == yaml.DoubleQuotedStyle || node.Style == yaml.SingleQuotedStyle) {
		node.Style = 0
	}
	for _, child := range node.Content {
		stripQuotedStyle(child)
	}
}

func childMapping(parent *yaml.Node, key string) *yaml.Node {
	value := findValue(parent, key)
	if value == nil || value.Kind != yaml.MappingNode {
		return nil
	}
	return value
}

func findValue(parent *yaml.Node, key string) *yaml.Node {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return nil
	}
	for index := 0; index+1 < len(parent.Content); index += 2 {
		if parent.Content[index].Value == key {
			return parent.Content[index+1]
		}
	}
	return nil
}

func removeKey(parent *yaml.Node, key string) {
	if parent == nil || parent.Kind != yaml.MappingNode {
		return
	}
	content := make([]*yaml.Node, 0, len(parent.Content))
	for index := 0; index+1 < len(parent.Content); index += 2 {
		if parent.Content[index].Value == key {
			continue
		}
		content = append(content, parent.Content[index], parent.Content[index+1])
	}
	parent.Content = content
}

// prepareNewNode 把 JSON 解析出来的节点整理成手写 YAML 的样子：
// 映射/序列去掉 JSON 的紧凑样式改回块样式，整数按键名惯例写成 0x。
// 空映射和空序列保留紧凑样式，写成 {} 和 []。
func prepareNewNode(node *yaml.Node, hint string) {
	if node == nil {
		return
	}
	switch node.Kind {
	case yaml.ScalarNode:
		node.Style = 0
		if node.Tag == "!!int" {
			if number, parseErr := strconv.ParseInt(node.Value, 10, 64); parseErr == nil {
				if width, isHex := hexHintWidth(hint); isHex {
					node.Value = formatHex(number, width)
				}
			}
		}
	case yaml.MappingNode:
		if len(node.Content) > 0 {
			node.Style = 0
		}
		for index := 0; index+1 < len(node.Content); index += 2 {
			node.Content[index].Style = 0
			prepareNewNode(node.Content[index+1], node.Content[index].Value)
		}
	case yaml.SequenceNode:
		if len(node.Content) > 0 {
			node.Style = 0
		}
		for _, child := range node.Content {
			prepareNewNode(child, hint)
		}
	}
}

// mergeNode 把 source 合并进 target：语义相同就一个字节都不改，不同才就地改值。
func mergeNode(target, source *yaml.Node, hint string) {
	if target == nil || source == nil {
		return
	}
	switch {
	case target.Kind == yaml.ScalarNode && source.Kind == yaml.ScalarNode:
		mergeScalar(target, source, hint)
	case target.Kind == yaml.MappingNode && source.Kind == yaml.MappingNode:
		mergeMapping(target, source)
	case target.Kind == yaml.SequenceNode && source.Kind == yaml.SequenceNode:
		mergeSequence(target, source, hint)
	default:
		replaceNode(target, source)
	}
}

func mergeScalar(target, source *yaml.Node, hint string) {
	current, currentErr := decodeNode(target)
	wanted, wantedErr := decodeNode(source)
	if currentErr == nil && wantedErr == nil && equalValue(current, wanted) {
		return
	}
	text := source.Value
	if source.Tag == "!!int" {
		if number, parseErr := strconv.ParseInt(source.Value, 10, 64); parseErr == nil {
			if width, isHex := hexWidth(target.Value); isHex {
				text = formatHex(number, width)
			} else if width, isHexHint := hexHintWidth(hint); isHexHint {
				text = formatHex(number, width)
			}
		}
	}
	target.Tag = source.Tag
	target.Value = text
	if target.Style == yaml.DoubleQuotedStyle || target.Style == yaml.SingleQuotedStyle {
		target.Style = 0
	}
}

func mergeMapping(target, source *yaml.Node) {
	if target.Style == yaml.FlowStyle && len(source.Content) > 0 {
		target.Style = 0
	}
	positions := make(map[string]int, len(source.Content)/2)
	for index := 0; index+1 < len(source.Content); index += 2 {
		positions[source.Content[index].Value] = index
	}
	seen := make(map[string]struct{}, len(source.Content)/2)
	content := make([]*yaml.Node, 0, len(source.Content)+2)
	// 已有键按原顺序保留，值就地合并；source 里没有的键等于删除。
	for index := 0; index+1 < len(target.Content); index += 2 {
		keyNode := target.Content[index]
		position, keep := positions[keyNode.Value]
		if !keep {
			continue
		}
		seen[keyNode.Value] = struct{}{}
		mergeNode(target.Content[index+1], source.Content[position+1], keyNode.Value)
		content = append(content, keyNode, target.Content[index+1])
	}
	// 新键按 source 的顺序追加到末尾。
	for index := 0; index+1 < len(source.Content); index += 2 {
		key := source.Content[index].Value
		if _, exists := seen[key]; exists {
			continue
		}
		keyNode := source.Content[index]
		keyNode.Style = 0
		prepareNewNode(source.Content[index+1], key)
		content = append(content, keyNode, source.Content[index+1])
	}
	target.Content = content
}

func mergeSequence(target, source *yaml.Node, hint string) {
	existing := len(target.Content)
	common := existing
	if len(source.Content) < common {
		common = len(source.Content)
	}
	for index := 0; index < common; index++ {
		mergeNode(target.Content[index], source.Content[index], hint)
	}
	if existing > common {
		target.Content = target.Content[:common]
	}
	for index := common; index < len(source.Content); index++ {
		prepareNewNode(source.Content[index], hint)
		target.Content = append(target.Content, source.Content[index])
	}
}

func replaceNode(target, source *yaml.Node) {
	head, line, foot := target.HeadComment, target.LineComment, target.FootComment
	*target = *source
	target.HeadComment, target.LineComment, target.FootComment = head, line, foot
	target.Anchor, target.Alias = "", nil
}

// equalValue 比较两个已解码的配置值；数字按数值比较，0 与 0.0 视为相同。
func equalValue(left, right any) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	if leftNumber, isNumber := asNumber(left); isNumber {
		rightNumber, rightIsNumber := asNumber(right)
		return rightIsNumber && leftNumber == rightNumber
	}
	return reflect.DeepEqual(left, right)
}

// hexWidth 判断标量是否写成 0x 十六进制，返回数字位数。
func hexWidth(text string) (int, bool) {
	lower := strings.ToLower(text)
	if !strings.HasPrefix(lower, "0x") || len(lower) < 3 {
		return 0, false
	}
	for _, char := range lower[2:] {
		if !strings.ContainsRune("0123456789abcdef", char) {
			return 0, false
		}
	}
	return len(lower) - 2, true
}

// hexHintWidth 给出按惯例写成十六进制的键的位数：CAN 标识 3 位、Debug 消息 2 位。
func hexHintWidth(hint string) (int, bool) {
	switch hint {
	case "tx_id", "rx_id", "rx_ids":
		return 3, true
	case "messages":
		return 2, true
	default:
		return 0, false
	}
}

func formatHex(value int64, width int) string {
	if width < 1 {
		width = 1
	}
	return fmt.Sprintf("0x%0*x", width, value)
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

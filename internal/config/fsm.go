package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ─────────────────────────────────────────────────────────────────────────────
// 状态机（Mode Manager）
//
// 规格见 doc/design/state_machine.md。
//
// 配置是 Mermaid 子集：状态图写在 config/fsm/<名字>.md 正文里的第一个
// ```mermaid 代码块中。解析器只认已确认稳定的子集，遇到不认识的写法必须
// 报错并给出行号，不静默忽略——Mermaid 会演进，静默忽略等于把错误推到
// 固件里才暴露。
// ─────────────────────────────────────────────────────────────────────────────

// FsmState 是状态机里的一个状态。
type FsmState struct {
	// Name 是状态名；via 展开出的过渡状态以 __via_ 开头。
	Name string
	// Via 非空表示这是过渡状态，值是对应的过渡动作名。
	Via string
}

// FsmEdge 是 via 展开后的一条转移边。
type FsmEdge struct {
	From string
	To   string
	// When 是谓词成员名（when_xxx），空表示没有守卫。
	When string
	// TimeoutMs 是源状态驻留超时，0 表示没有超时。
	TimeoutMs int64
	// Always 表示无条件直连（via 链内部）。
	Always bool
	// Via 是进入目标状态时执行的过渡动作；目标是普通状态时为空。
	Via string
}

// FsmMachine 是解析出来的状态机。
type FsmMachine struct {
	// Name 是状态机名字，取自文件名。
	Name string
	// Initial 是初始状态名。
	Initial string
	// States 按名字索引。
	States map[string]FsmState
	// Order 是状态的展示顺序：普通状态在前（出现顺序），过渡状态在后（出现顺序）。
	Order []string
	// Edges 是展开后的转移边，按声明顺序。
	Edges []FsmEdge
	// Conditions 是守卫条件名（边上 when(...) 的参数），按出现顺序。
	Conditions []string
	// Guards 是守卫成员名（when_<条件名>），按出现顺序。
	Guards []string
	// Updates 是每周期行为成员名（update_<状态名>），按状态出现顺序。
	Updates []string
	// Actions 是过渡动作成员名（边上 via(...) 的参数），按出现顺序。
	Actions []string
	// Warnings 是语义警告：不可达状态、无出边状态。
	Warnings []string
}

// FsmError 是状态机配置里的一处问题，带文件名与行号。
type FsmError struct {
	File    string
	Line    int
	Message string
}

func (e *FsmError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.File, e.Message)
}

// fsmViaPrefix 是生成器保留的状态名前缀。
const fsmViaPrefix = "__via_"

// fsmTimeoutMinMs 与 fsmTimeoutMaxMs 是 timeout 的合法范围。
const (
	fsmTimeoutMinMs = 1
	fsmTimeoutMaxMs = 600000
)

// FsmDirectory 是状态机配置文件的目录名（相对项目根）。
const FsmDirectory = "fsm"

// FsmFileExtension 是状态机配置文件的扩展名。
const FsmFileExtension = ".md"

// 状态机接线的三行。应用侧只需要它们：增删状态机只改聚合头，
// 应用源文件一个字节都不用动。
const (
	// FsmRobotsInclude 是 Robot 要引用的聚合头。
	FsmRobotsInclude = `#include "generated/fsm_robots_generated.hpp"`
	// FsmMembersMacro 是 Robot 类里要写的成员宏。
	FsmMembersMacro = "EGA_ROBOT_FSM_MEMBERS"
	// FsmStepCall 是 pipeline::update 里要写的推进调用。
	FsmStepCall = "ega::generated::fsm::step(robot, context, context.cycle.dt);"
)

// 接线所在的文件（相对项目根）。
const (
	// FsmRobotsGeneratedName 是聚合头在生成目录里的文件名。
	FsmRobotsGeneratedName = "fsm_robots_generated.hpp"
	// FsmRobotHeader 是应用侧持有状态机成员的文件。
	FsmRobotHeader = "app/robot.hpp"
	// FsmUpdateSource 是应用侧推进状态机的文件。
	FsmUpdateSource = "app/pipeline/update.cpp"
)

// FsmDirectoryPath 返回状态机配置目录的绝对路径。
func FsmDirectoryPath(root string) string {
	return filepath.Join(root, "config", FsmDirectory)
}

// FsmFilePath 返回某个状态机配置文件的绝对路径。
func FsmFilePath(root, name string) string {
	return filepath.Join(FsmDirectoryPath(root), name+FsmFileExtension)
}

// FsmActionsPath 返回某个状态机的动作类头文件路径。
func FsmActionsPath(root, name string) string {
	return filepath.Join(root, "app", FsmDirectory, name+"_actions.hpp")
}

// FsmRobotsGeneratedPath 返回状态机聚合头的路径。
func FsmRobotsGeneratedPath(root string) string {
	return filepath.Join(root, "app", "generated", FsmRobotsGeneratedName)
}

// FsmGeneratedPath 返回某个状态机的生成头文件路径。
func FsmGeneratedPath(root, name string) string {
	return filepath.Join(root, "app", "generated", "fsm_"+name+"_generated.hpp")
}

// FsmNames 列出 config/fsm 下已有的状态机，按名字排序。
func FsmNames(root string) ([]string, error) {
	entries, err := os.ReadDir(FsmDirectoryPath(root))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, &ConfigError{Message: "读取 " + FsmDirectoryPath(root) + " 失败: " + err.Error()}
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, FsmFileExtension) {
			continue
		}
		names = append(names, strings.TrimSuffix(name, FsmFileExtension))
	}
	sort.Strings(names)
	return names, nil
}

// ParseFsmFile 读取并解析一个状态机配置文件。
func ParseFsmFile(path string) (*FsmMachine, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		return nil, &ConfigError{Message: "读取状态机配置失败: " + path}
	}
	name := strings.TrimSuffix(filepath.Base(path), FsmFileExtension)
	return ParseFsm(path, name, source)
}

// ParseFsm 解析状态机内容：取正文第一个 mermaid 代码块。
func ParseFsm(path, name string, source []byte) (*FsmMachine, error) {
	text := strings.ReplaceAll(string(source), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	block, start, found := fsmMermaidBlock(lines)
	if !found {
		return nil, &FsmError{File: path, Message: "正文里没有 mermaid 代码块"}
	}
	machine, err := parseFsmMermaid(path, name, block, start)
	if err != nil {
		return nil, err
	}
	return machine, nil
}

// fsmMermaidBlock 取出正文里第一个 mermaid 代码块，返回块内容与块首行的行号。
func fsmMermaidBlock(lines []string) ([]string, int, bool) {
	for index := 0; index < len(lines); index++ {
		trimmed := strings.TrimSpace(lines[index])
		if !strings.HasPrefix(trimmed, "```") {
			continue
		}
		info := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
		if !strings.EqualFold(info, "mermaid") {
			// 不是 mermaid 块：跳过整个围栏，避免把别的代码块当状态图。
			for cursor := index + 1; cursor < len(lines); cursor++ {
				if strings.TrimSpace(lines[cursor]) == "```" {
					index = cursor
					break
				}
			}
			continue
		}
		content := make([]string, 0, 16)
		for cursor := index + 1; cursor < len(lines); cursor++ {
			if strings.TrimSpace(lines[cursor]) == "```" {
				return content, index + 2, true
			}
			content = append(content, lines[cursor])
		}
		return content, index + 2, true
	}
	return nil, 0, false
}

// fsmRawEdge 是还没展开 via 的一条原始转移。
type fsmRawEdge struct {
	from    string
	to      string
	attrs   fsmAttributes
	line    int
	initial bool
}

// fsmAttributes 是一条边标签里的机器属性。
type fsmAttributes struct {
	condition  string
	hasWhen    bool
	timeoutMs  int64
	hasTimeout bool
	via        []string
	hasVia     bool
}

// parseFsmMermaid 解析 mermaid 子集。
func parseFsmMermaid(path, name string, block []string, startLine int) (*FsmMachine, error) {
	raw := make([]fsmRawEdge, 0, 16)
	seenDiagram := false
	for offset, line := range block {
		number := startLine + offset
		text := strings.TrimSpace(line)
		if text == "" || strings.HasPrefix(text, "%%") {
			continue
		}
		if !seenDiagram {
			if text != "stateDiagram-v2" {
				return nil, &FsmError{File: path, Line: number, Message: "mermaid 代码块必须以 stateDiagram-v2 开头"}
			}
			seenDiagram = true
			continue
		}
		if strings.HasPrefix(text, "direction ") {
			continue
		}
		if !strings.Contains(text, "-->") {
			return nil, &FsmError{File: path, Line: number, Message: "不支持的写法: " + text}
		}
		edge, err := parseFsmTransition(path, text, number)
		if err != nil {
			return nil, err
		}
		raw = append(raw, edge)
	}
	if !seenDiagram {
		return nil, &FsmError{File: path, Message: "mermaid 代码块缺少 stateDiagram-v2"}
	}
	return buildFsmMachine(path, name, raw)
}

// parseFsmTransition 解析一行转移：来源、目标与可选标签。
func parseFsmTransition(path, text string, line int) (fsmRawEdge, error) {
	parts := strings.Split(text, "-->")
	if len(parts) != 2 {
		return fsmRawEdge{}, &FsmError{File: path, Line: line, Message: "一条转移只能有一个 -->"}
	}
	from := strings.TrimSpace(parts[0])
	target := strings.TrimSpace(parts[1])
	label := ""
	if index := strings.Index(target, ":"); index >= 0 {
		label = strings.TrimSpace(target[index+1:])
		target = strings.TrimSpace(target[:index])
	}
	edge := fsmRawEdge{from: from, to: target, line: line}
	if from == "[*]" {
		edge.initial = true
	} else if err := checkFsmName(path, line, from); err != nil {
		return fsmRawEdge{}, err
	}
	if target == "[*]" {
		return fsmRawEdge{}, &FsmError{File: path, Line: line, Message: "不支持以 [*] 结束的转移"}
	}
	if err := checkFsmName(path, line, target); err != nil {
		return fsmRawEdge{}, err
	}
	attrs, err := parseFsmLabel(path, label, line)
	if err != nil {
		return fsmRawEdge{}, err
	}
	edge.attrs = attrs
	return edge, nil
}

// checkFsmName 校验状态名：合法标识符，不是 C++ 关键字，不占用生成器前缀。
func checkFsmName(path string, line int, name string) error {
	if !isMemberName(name) {
		return &FsmError{File: path, Line: line, Message: "状态名非法: " + name}
	}
	if strings.HasPrefix(name, fsmViaPrefix) {
		return &FsmError{File: path, Line: line, Message: fsmViaPrefix + " 前缀保留给生成器: " + name}
	}
	return nil
}

// fsmAttributeKeywords 是边标签里被当成机器属性的关键字。
var fsmAttributeKeywords = []string{"when", "timeout", "via"}

// parseFsmLabel 从边标签里认出 when/timeout/via 三种机器属性，其余文本忽略。
func parseFsmLabel(path, label string, line int) (fsmAttributes, error) {
	attrs := fsmAttributes{}
	for index := 0; index < len(label); {
		keyword, rest, ok := fsmAttributeAt(label, index)
		if !ok {
			index++
			continue
		}
		close := strings.Index(rest, ")")
		if close < 0 {
			return attrs, &FsmError{File: path, Line: line, Message: "标签里的 " + keyword + " 缺少右括号"}
		}
		args := strings.TrimSpace(rest[1:close])
		index = len(label) - len(rest) + close + 1
		switch keyword {
		case "when":
			if attrs.hasWhen {
				return attrs, &FsmError{File: path, Line: line, Message: "一条转移只能有一个 when"}
			}
			if !isMemberName(args) {
				return attrs, &FsmError{File: path, Line: line, Message: "when 的条件名非法: " + args}
			}
			attrs.condition = args
			attrs.hasWhen = true
		case "timeout":
			if attrs.hasTimeout {
				return attrs, &FsmError{File: path, Line: line, Message: "一条转移只能有一个 timeout"}
			}
			value, err := strconv.ParseInt(args, 10, 64)
			if err != nil {
				return attrs, &FsmError{File: path, Line: line, Message: "timeout 必须是整数毫秒: " + args}
			}
			if value < fsmTimeoutMinMs || value > fsmTimeoutMaxMs {
				return attrs, &FsmError{File: path, Line: line, Message: "timeout 必须在 1 到 600000 毫秒之间: " + args}
			}
			attrs.timeoutMs = value
			attrs.hasTimeout = true
		case "via":
			if attrs.hasVia {
				return attrs, &FsmError{File: path, Line: line, Message: "一条转移只能有一个 via"}
			}
			list := make([]string, 0, 2)
			for _, part := range strings.Split(args, ",") {
				action := strings.TrimSpace(part)
				if action == "" {
					return attrs, &FsmError{File: path, Line: line, Message: "via 列表里有空项"}
				}
				if !isMemberName(action) {
					return attrs, &FsmError{File: path, Line: line, Message: "via 的动作名非法: " + action}
				}
				list = append(list, action)
			}
			attrs.via = list
			attrs.hasVia = true
		}
	}
	return attrs, nil
}

// fsmAttributeAt 判断 label 的 index 处是不是一个机器属性关键字。
func fsmAttributeAt(label string, index int) (string, string, bool) {
	for _, keyword := range fsmAttributeKeywords {
		if !strings.HasPrefix(label[index:], keyword) {
			continue
		}
		if index > 0 {
			previous := label[index-1]
			if previous == '_' || isFsmAlphaNum(previous) {
				continue
			}
		}
		rest := label[index+len(keyword):]
		if !strings.HasPrefix(rest, "(") {
			continue
		}
		return keyword, rest, true
	}
	return "", "", false
}

func isFsmAlphaNum(char byte) bool {
	return (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
		(char >= '0' && char <= '9')
}

// buildFsmMachine 把原始转移展开成状态与边，并做语义校验。
func buildFsmMachine(path, name string, raw []fsmRawEdge) (*FsmMachine, error) {
	machine := &FsmMachine{Name: name, States: map[string]FsmState{}}
	normal := make([]string, 0, 8)
	via := make([]string, 0, 8)
	register := func(state FsmState) {
		if _, exists := machine.States[state.Name]; exists {
			return
		}
		machine.States[state.Name] = state
		if state.Via == "" {
			normal = append(normal, state.Name)
		} else {
			via = append(via, state.Name)
		}
	}

	initialCount := 0
	seenEdge := map[string]int{}
	viaCounter := map[string]int{}
	viaOf := func(target string) string {
		return machine.States[target].Via
	}
	chain := func(attrs fsmAttributes) []string {
		names := make([]string, 0, len(attrs.via))
		for _, action := range attrs.via {
			index := viaCounter[action]
			viaCounter[action] = index + 1
			state := fsmViaPrefix + action
			if index > 0 {
				state = fmt.Sprintf("%s%s_%d", fsmViaPrefix, action, index+1)
			}
			register(FsmState{Name: state, Via: action})
			names = append(names, state)
		}
		return names
	}

	for _, edge := range raw {
		key := edge.from + "\x00" + edge.to
		if previous, exists := seenEdge[key]; exists {
			return nil, &FsmError{File: path, Line: edge.line,
				Message: fmt.Sprintf("转移重复定义（第 %d 行已写过 %s --> %s）", previous, edge.from, edge.to)}
		}
		seenEdge[key] = edge.line

		if edge.initial {
			initialCount++
			if initialCount > 1 {
				return nil, &FsmError{File: path, Line: edge.line, Message: "初始状态只能声明一次"}
			}
			if edge.attrs.hasWhen || edge.attrs.hasTimeout {
				return nil, &FsmError{File: path, Line: edge.line, Message: "初始转移不支持 when/timeout"}
			}
			names := chain(edge.attrs)
			if len(names) == 0 {
				register(FsmState{Name: edge.to})
				machine.Initial = edge.to
				continue
			}
			machine.Initial = names[0]
			for index := 0; index+1 < len(names); index++ {
				machine.Edges = append(machine.Edges, FsmEdge{
					From: names[index], To: names[index+1], Always: true, Via: viaOf(names[index+1]),
				})
			}
			machine.Edges = append(machine.Edges, FsmEdge{
				From: names[len(names)-1], To: edge.to, Always: true, Via: viaOf(edge.to),
			})
			continue
		}

		register(FsmState{Name: edge.from})
		register(FsmState{Name: edge.to})
		names := chain(edge.attrs)
		if len(names) == 0 {
			machine.Edges = append(machine.Edges, FsmEdge{
				From: edge.from, To: edge.to, When: fsmGuardName(edge.attrs), TimeoutMs: edge.attrs.timeoutMs,
				Always: fsmAlways(edge.attrs), Via: viaOf(edge.to),
			})
			continue
		}
		machine.Edges = append(machine.Edges, FsmEdge{
			From: edge.from, To: names[0], When: fsmGuardName(edge.attrs), TimeoutMs: edge.attrs.timeoutMs,
			Always: fsmAlways(edge.attrs), Via: viaOf(names[0]),
		})
		for index := 0; index+1 < len(names); index++ {
			machine.Edges = append(machine.Edges, FsmEdge{
				From: names[index], To: names[index+1], Always: true, Via: viaOf(names[index+1]),
			})
		}
		machine.Edges = append(machine.Edges, FsmEdge{
			From: names[len(names)-1], To: edge.to, Always: true, Via: viaOf(edge.to),
		})
	}

	if initialCount == 0 {
		return nil, &FsmError{File: path, Message: "缺少初始状态: 需要一行 [*] --> <状态名>"}
	}

	machine.Order = append(append([]string{}, normal...), via...)
	for _, state := range machine.Order {
		if machine.States[state].Via == "" {
			machine.Updates = append(machine.Updates, "update_"+state)
		}
	}
	for _, edge := range raw {
		if edge.attrs.hasWhen && !fsmContains(machine.Conditions, edge.attrs.condition) {
			machine.Conditions = append(machine.Conditions, edge.attrs.condition)
		}
		for _, action := range edge.attrs.via {
			if !fsmContains(machine.Actions, action) {
				machine.Actions = append(machine.Actions, action)
			}
		}
	}
	for _, condition := range machine.Conditions {
		machine.Guards = append(machine.Guards, "when_"+condition)
	}
	if err := checkFsmContracts(path, machine); err != nil {
		return nil, err
	}
	machine.Warnings = fsmWarnings(machine)
	return machine, nil
}

// fsmGuardName 返回守卫成员名。
func fsmGuardName(attrs fsmAttributes) string {
	if !attrs.hasWhen {
		return ""
	}
	return "when_" + attrs.condition
}

// fsmAlways 判断一条边是不是无条件边：既没有守卫也没有超时，成立条件恒为真。
func fsmAlways(attrs fsmAttributes) bool {
	return !attrs.hasWhen && !attrs.hasTimeout
}

func fsmContains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// checkFsmContracts 校验动作名与谓词名不与派生成员名重名。
func checkFsmContracts(path string, machine *FsmMachine) error {
	for _, action := range machine.Actions {
		if fsmContains(machine.Updates, action) {
			return &FsmError{File: path, Message: "via 的动作名 " + action + " 与每周期行为成员重名"}
		}
		if fsmContains(machine.Guards, action) {
			return &FsmError{File: path, Message: "via 的动作名 " + action + " 与谓词成员重名"}
		}
	}
	for _, condition := range machine.Conditions {
		if fsmContains(machine.Updates, condition) {
			return &FsmError{File: path, Message: "when 的条件名 " + condition + " 与每周期行为成员重名"}
		}
	}
	return nil
}

// ReachableStates 返回从初始状态可达的状态集合。
func (m *FsmMachine) ReachableStates() map[string]bool {
	reachable := map[string]bool{}
	queue := []string{m.Initial}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if reachable[current] {
			continue
		}
		reachable[current] = true
		for _, edge := range m.Edges {
			if edge.From == current && !reachable[edge.To] {
				queue = append(queue, edge.To)
			}
		}
	}
	return reachable
}

// fsmWarnings 计算语义警告：不可达状态与无出边状态。
func fsmWarnings(machine *FsmMachine) []string {
	warnings := make([]string, 0, 4)
	reachable := machine.ReachableStates()
	outgoing := map[string]int{}
	for _, edge := range machine.Edges {
		outgoing[edge.From]++
	}
	for _, state := range machine.Order {
		if !reachable[state] {
			warnings = append(warnings, "状态 "+state+" 不可达")
		}
		if outgoing[state] == 0 {
			warnings = append(warnings, "状态 "+state+" 没有出边")
		}
	}
	return warnings
}

// SortedStates 返回按名字字典序排列的状态名；状态 ID 按这个顺序分配。
func (m *FsmMachine) SortedStates() []string {
	names := make([]string, 0, len(m.States))
	for name := range m.States {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// FsmNames 返回目标配置显式引用的状态机名字。
func (c *Config) FsmNames() []string {
	if c == nil {
		return nil
	}
	items := sequence(mustGet(c.Values, "fsm"))
	names := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := asString(item)
		if !ok {
			continue
		}
		names = append(names, text)
	}
	return names
}

// FsmMachines 解析目标配置引用的全部状态机。
//
// 解析失败的文件由 Validate 报告（带文件名与行号）；这里只返回能解析的，
// 让生成流程在配置已经校验通过的前提下拿到干净的图。
func (c *Config) FsmMachines() []*FsmMachine {
	names := c.FsmNames()
	machines := make([]*FsmMachine, 0, len(names))
	for _, name := range names {
		machine, err := ParseFsmFile(FsmFilePath(c.Root, name))
		if err != nil {
			continue
		}
		machines = append(machines, machine)
	}
	return machines
}

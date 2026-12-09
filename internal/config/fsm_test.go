package config

import (
	"strings"
	"testing"
)

// 状态机解析器与生成器：Mermaid 子集解析、via 展开、错误行号与渲染结果。
//
// 生成物的逐字节比对由 golden 基线负责，这里只测语义。

// fsmSource 拼一个只含 mermaid 代码块的配置文件：代码块第一行落在文件第 4 行。
func fsmSource(body string) []byte {
	return []byte("# 说明\n\n```mermaid\n" + body + "\n```\n")
}

// fsmParse 解析一段 mermaid 正文。
func fsmParse(t *testing.T, body string) *FsmMachine {
	t.Helper()
	machine, err := ParseFsm("config/fsm/probe.md", "probe", fsmSource(body))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	return machine
}

// fsmExpectError 断言解析失败，并核对行号与消息片段。
func fsmExpectError(t *testing.T, body string, line int, message string) {
	t.Helper()
	_, err := ParseFsm("config/fsm/probe.md", "probe", fsmSource(body))
	if err == nil {
		t.Fatalf("应当报错: %s", body)
	}
	fsmErr, ok := err.(*FsmError)
	if !ok {
		t.Fatalf("错误类型不对: %T %v", err, err)
	}
	if fsmErr.Line != line {
		t.Errorf("行号不对: 期望 %d，实际 %d (%s)", line, fsmErr.Line, fsmErr.Message)
	}
	if !strings.Contains(fsmErr.Message, message) {
		t.Errorf("消息不对: 期望包含 %q，实际 %q", message, fsmErr.Message)
	}
}

// fsmEdge 找出从 from 出发的第一条边。
func fsmEdge(t *testing.T, machine *FsmMachine, from string) FsmEdge {
	t.Helper()
	for _, edge := range machine.Edges {
		if edge.From == from {
			return edge
		}
	}
	t.Fatalf("状态 %s 没有出边", from)
	return FsmEdge{}
}

// fsmEqual 比较两个字符串列表。
func fsmEqual(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func TestParseFsmUnconditionalEdge(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    direction TB",
		"",
		"    [*] --> idle",
		"    idle --> run",
	}, "\n"))

	if machine.Initial != "idle" {
		t.Errorf("初始状态不对: %s", machine.Initial)
	}
	if !fsmEqual(machine.Order, []string{"idle", "run"}) {
		t.Errorf("状态顺序不对: %v", machine.Order)
	}
	edge := fsmEdge(t, machine, "idle")
	if !edge.Always {
		t.Error("没有守卫也没有超时的边应当是无条件边")
	}
	if edge.When != "" || edge.TimeoutMs != 0 {
		t.Errorf("无条件边不该带条件: when=%q timeout=%d", edge.When, edge.TimeoutMs)
	}
	if !fsmEqual(machine.Updates, []string{"update_idle", "update_run"}) {
		t.Errorf("每周期行为成员不对: %v", machine.Updates)
	}
	if len(machine.Guards) != 0 || len(machine.Actions) != 0 {
		t.Errorf("不该有谓词或动作: guards=%v actions=%v", machine.Guards, machine.Actions)
	}
}

func TestParseFsmGuardAndTimeout(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> calibrate : when(remote_calibrate)",
		"    calibrate --> fault : timeout(3000)",
	}, "\n"))

	if !fsmEqual(machine.Conditions, []string{"remote_calibrate"}) {
		t.Errorf("条件名不对: %v", machine.Conditions)
	}
	if !fsmEqual(machine.Guards, []string{"when_remote_calibrate"}) {
		t.Errorf("谓词成员名不对: %v", machine.Guards)
	}
	guard := fsmEdge(t, machine, "idle")
	if guard.When != "when_remote_calibrate" || guard.Always {
		t.Errorf("守卫边不对: %+v", guard)
	}
	timeout := fsmEdge(t, machine, "calibrate")
	if timeout.TimeoutMs != 3000 || timeout.When != "" || timeout.Always {
		t.Errorf("超时边不对: %+v", timeout)
	}
}

func TestParseFsmViaExpansion(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> calibrate : when(x) via(exit_idle, enter_calibrate)",
	}, "\n"))

	// 普通状态在前，过渡状态在后。
	if !fsmEqual(machine.Order, []string{"idle", "calibrate", "__via_exit_idle", "__via_enter_calibrate"}) {
		t.Errorf("状态顺序不对: %v", machine.Order)
	}
	if !fsmEqual(machine.Actions, []string{"exit_idle", "enter_calibrate"}) {
		t.Errorf("动作名不对: %v", machine.Actions)
	}
	if !fsmEqual(machine.Updates, []string{"update_idle", "update_calibrate"}) {
		t.Errorf("过渡状态不该有每周期行为: %v", machine.Updates)
	}

	// 动作归属过渡状态：源状态 → 过渡 → 过渡 → 目标。
	if len(machine.Edges) != 3 {
		t.Fatalf("边数不对: %d (%+v)", len(machine.Edges), machine.Edges)
	}
	first := machine.Edges[0]
	if first.From != "idle" || first.To != "__via_exit_idle" || first.Via != "exit_idle" {
		t.Errorf("第一条边不对: %+v", first)
	}
	if first.When != "when_x" {
		t.Errorf("第一条边应当带守卫: %+v", first)
	}
	second := machine.Edges[1]
	if second.From != "__via_exit_idle" || second.To != "__via_enter_calibrate" || !second.Always {
		t.Errorf("过渡边不对: %+v", second)
	}
	third := machine.Edges[2]
	if third.From != "__via_enter_calibrate" || third.To != "calibrate" || !third.Always {
		t.Errorf("收尾边不对: %+v", third)
	}
}

func TestParseFsmViaNameReused(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> work : via(step)",
		"    work --> idle : via(step)",
	}, "\n"))

	// 同一个动作名第二次出现要加后缀，否则两条边上的过渡状态会撞名。
	if !fsmEqual(machine.Order, []string{"idle", "work", "__via_step", "__via_step_2"}) {
		t.Errorf("状态顺序不对: %v", machine.Order)
	}
	if !fsmEqual(machine.Actions, []string{"step"}) {
		t.Errorf("动作名应当去重: %v", machine.Actions)
	}
}

func TestParseFsmInitialWithVia(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle : via(enter_idle)",
	}, "\n"))

	// 初始状态就是过渡状态。
	if machine.Initial != "__via_enter_idle" {
		t.Errorf("初始状态不对: %s", machine.Initial)
	}
	if len(machine.Edges) != 1 {
		t.Fatalf("边数不对: %d", len(machine.Edges))
	}
	edge := machine.Edges[0]
	if edge.From != "__via_enter_idle" || edge.To != "idle" || !edge.Always {
		t.Errorf("初始边不对: %+v", edge)
	}
}

func TestParseFsmSkipsCommentsAndOtherBlocks(t *testing.T) {
	source := []byte(strings.Join([]string{
		"# 说明",
		"",
		"```go",
		"int main() { return 0; }",
		"```",
		"",
		"```mermaid",
		"stateDiagram-v2",
		"    [*] --> idle",
		"    %% 这是注释",
		"    idle --> run",
		"```",
	}, "\n"))
	machine, err := ParseFsm("config/fsm/probe.md", "probe", source)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !fsmEqual(machine.Order, []string{"idle", "run"}) {
		t.Errorf("状态顺序不对: %v", machine.Order)
	}
}

func TestParseFsmWarnings(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> run",
		"    lonely --> other",
	}, "\n"))

	warnings := strings.Join(machine.Warnings, "|")
	for _, expected := range []string{"状态 run 没有出边", "状态 lonely 不可达", "状态 other 不可达"} {
		if !strings.Contains(warnings, expected) {
			t.Errorf("缺少警告 %q: %v", expected, machine.Warnings)
		}
	}
}

func TestParseFsmReachableStates(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> run",
		"    lonely --> other",
	}, "\n"))

	reachable := machine.ReachableStates()
	if !reachable["idle"] || !reachable["run"] {
		t.Errorf("idle 与 run 应当可达: %v", reachable)
	}
	if reachable["lonely"] || reachable["other"] {
		t.Errorf("lonely 与 other 不该可达: %v", reachable)
	}
}

func TestParseFsmErrors(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		line    int
		message string
	}{
		{
			name:    "代码块不是状态图",
			body:    "flowchart TD\n    a --> b",
			line:    4,
			message: "必须以 stateDiagram-v2 开头",
		},
		{
			name:    "不支持的写法",
			body:    "stateDiagram-v2\n    state idle {",
			line:    5,
			message: "不支持的写法",
		},
		{
			name:    "缺初始状态",
			body:    "stateDiagram-v2\n    idle --> run",
			line:    0,
			message: "缺少初始状态",
		},
		{
			name:    "两个初始状态",
			body:    "stateDiagram-v2\n    [*] --> idle\n    [*] --> run",
			line:    6,
			message: "初始状态只能声明一次",
		},
		{
			name:    "初始转移不能带守卫",
			body:    "stateDiagram-v2\n    [*] --> idle : when(x)",
			line:    5,
			message: "初始转移不支持 when/timeout",
		},
		{
			name:    "初始转移不能带超时",
			body:    "stateDiagram-v2\n    [*] --> idle : timeout(100)",
			line:    5,
			message: "初始转移不支持 when/timeout",
		},
		{
			name:    "转移重复定义",
			body:    "stateDiagram-v2\n    [*] --> idle\n    idle --> run\n    idle --> run",
			line:    7,
			message: "转移重复定义",
		},
		{
			name:    "守卫括号没闭合",
			body:    "stateDiagram-v2\n    [*] --> idle\n    idle --> run : when(x",
			line:    6,
			message: "缺少右括号",
		},
		{
			name:    "超时越界",
			body:    "stateDiagram-v2\n    [*] --> idle\n    idle --> run : timeout(0)",
			line:    6,
			message: "timeout 必须在 1 到 600000 毫秒之间",
		},
		{
			name:    "超时不是整数",
			body:    "stateDiagram-v2\n    [*] --> idle\n    idle --> run : timeout(abc)",
			line:    6,
			message: "timeout 必须是整数毫秒",
		},
		{
			name:    "状态名非法",
			body:    "stateDiagram-v2\n    [*] --> idle\n    idle --> 跑",
			line:    6,
			message: "状态名非法",
		},
		{
			name:    "生成器前缀保留",
			body:    "stateDiagram-v2\n    [*] --> idle\n    idle --> __via_x",
			line:    6,
			message: "__via_ 前缀保留给生成器",
		},
		{
			name:    "不能以 [*] 结束",
			body:    "stateDiagram-v2\n    [*] --> idle\n    idle --> [*]",
			line:    6,
			message: "不支持以 [*] 结束",
		},
		{
			name:    "一条转移只能有一个箭头",
			body:    "stateDiagram-v2\n    [*] --> idle\n    idle --> run --> more",
			line:    6,
			message: "一条转移只能有一个 -->",
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			fsmExpectError(t, item.body, item.line, item.message)
		})
	}
}

func TestParseFsmContractNameClash(t *testing.T) {
	// via 的动作名与每周期行为成员重名，生成的类会有两个同名成员。
	_, err := ParseFsm("config/fsm/probe.md", "probe", fsmSource(strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> x",
		"    x --> y : via(update_x)",
	}, "\n")))
	if err == nil {
		t.Fatal("应当报错")
	}
	if !strings.Contains(err.Error(), "与每周期行为成员重名") {
		t.Errorf("消息不对: %v", err)
	}
}

func TestParseFsmMissingMermaidBlock(t *testing.T) {
	_, err := ParseFsm("config/fsm/probe.md", "probe", []byte("# 只有说明，没有图\n"))
	if err == nil {
		t.Fatal("应当报错")
	}
	if !strings.Contains(err.Error(), "正文里没有 mermaid 代码块") {
		t.Errorf("消息不对: %v", err)
	}
}

func TestRenderFsmUnconditionalEdge(t *testing.T) {
	// 回归：没有守卫也没有超时的边曾经落到守卫分支，生成出 actions.(context)。
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> run",
	}, "\n"))
	output := RenderFsm(machine)

	if !strings.Contains(output, "return State::run;") {
		t.Errorf("无条件边应当直接跳转:\n%s", output)
	}
	if strings.Contains(output, "actions.(") {
		t.Errorf("生成代码里有空谓词调用:\n%s", output)
	}
}

func TestRenderFsmShadowsFollowingEdges(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> run",
		"    idle --> fault : when(x)",
	}, "\n"))
	output := RenderFsm(machine)

	if !strings.Contains(output, "后面 1 条出边被无条件边遮蔽") {
		t.Errorf("应当注明被遮蔽的出边:\n%s", output)
	}
}

func TestRenderFsmGuardsAndTimeouts(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> calibrate : when(remote_calibrate)",
		"    calibrate --> fault : timeout(3000)",
	}, "\n"))
	output := RenderFsm(machine)

	if !strings.Contains(output, "actions.when_remote_calibrate(context)") {
		t.Errorf("缺少守卫调用:\n%s", output)
	}
	if !strings.Contains(output, "elapsed_us_ >= 3000000U") {
		t.Errorf("超时没有换算成微秒:\n%s", output)
	}
	if !strings.Contains(output, "bool when_remote_calibrate(const ega::app::Context&) const;") {
		t.Errorf("契约清单缺少谓词:\n%s", output)
	}
	if !strings.Contains(output, "void update_idle(ega::app::Context&, float);") {
		t.Errorf("契约清单缺少每周期行为:\n%s", output)
	}
}

func TestRenderFsmContractListsViaActions(t *testing.T) {
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> calibrate : via(exit_idle, enter_calibrate)",
	}, "\n"))
	output := RenderFsm(machine)

	if !strings.Contains(output, "void exit_idle(ega::app::Context&);") {
		t.Errorf("契约清单缺少收尾动作:\n%s", output)
	}
	if !strings.Contains(output, "void enter_calibrate(ega::app::Context&);") {
		t.Errorf("契约清单缺少进入动作:\n%s", output)
	}
}

func TestRenderFsmMarksUnusedParametersWithoutGuards(t *testing.T) {
	// 全部边都没有守卫时，select_next 的两个参数一个都用不上。
	machine := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> run",
	}, "\n"))
	output := RenderFsm(machine)
	if !strings.Contains(output, "(void)actions;") || !strings.Contains(output, "(void)context;") {
		t.Errorf("没有守卫时应当标掉未使用的参数:\n%s", output)
	}

	guarded := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> run : when(start)",
	}, "\n"))
	if strings.Contains(RenderFsm(guarded), "(void)actions;") {
		t.Errorf("有守卫时参数用得上，不该标掉:\n%s", RenderFsm(guarded))
	}
}

func TestRenderFsmRobotsAggregatesStateMachines(t *testing.T) {
	chassis := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> run : when(start)",
	}, "\n"))
	chassis.Name = "chassis"
	gimbal := fsmParse(t, strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> run",
	}, "\n"))
	gimbal.Name = "gimbal"
	output := RenderFsmRobots([]*FsmMachine{chassis, gimbal})

	wants := []string{
		"#include \"fsm_chassis_generated.hpp\"",
		"#include \"fsm_gimbal_generated.hpp\"",
		"#include \"fsm/chassis_actions.hpp\"",
		"#include \"fsm/gimbal_actions.hpp\"",
		"#define EGA_ROBOT_FSM_MEMBERS",
		"ega::generated::fsm::chassis::Machine chassis_fsm_{};",
		"ega::app::fsm::chassis::Actions chassis_actions_{};",
		"ega::generated::fsm::gimbal::Machine gimbal_fsm_{};",
		"ega::app::fsm::gimbal::Actions gimbal_actions_{};",
		"robot.chassis_fsm_.step(robot.chassis_actions_, context, dt_seconds);",
		"robot.gimbal_fsm_.step(robot.gimbal_actions_, context, dt_seconds);",
	}
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("聚合头缺少 %q:\n%s", want, output)
		}
	}
	// 生成侧对 Context 零认知：dt 由调用方给。
	if strings.Contains(output, "context.cycle.dt") {
		t.Errorf("聚合头不该知道 Context 的字段:\n%s", output)
	}
}

func TestRenderFsmRobotsRendersEmptyShell(t *testing.T) {
	// 一个状态机都没有时聚合头照样生成：成员宏展开为空，step 是空转。
	// 应用侧那三行是固定契约，地基不能跟着配置消失。
	output := RenderFsmRobots(nil)

	wants := []string{
		"#define EGA_ROBOT_FSM_MEMBERS\n",
		"(void)robot;",
		"(void)context;",
		"(void)dt_seconds;",
	}
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Errorf("空壳聚合头缺少 %q:\n%s", want, output)
		}
	}
	// 空壳不该引任何状态机头。
	for _, unwanted := range []string{"#include \"fsm_", "_fsm_{}", "_actions_{}"} {
		if strings.Contains(output, unwanted) {
			t.Errorf("空壳聚合头不该有 %q:\n%s", unwanted, output)
		}
	}
}

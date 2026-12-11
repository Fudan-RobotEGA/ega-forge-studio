package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 状态机接线：应用侧的三行（聚合头引用、成员宏、推进调用）与配置的引用必须对得上。
//
// 对不上只有一种：引用了却没接线——状态机静静待着不跑。
//
// 接线了却没引用不算问题：聚合头永远生成，成员宏展开为空、step 是空转，
// 那三行留着照样编译得过。

// fsmWiringRobot 是没接线的 app/robot.hpp。
const fsmWiringRobot = `#pragma once

#include <cstdint>

#include "generated/device_instances_generated.hpp"

namespace ega::app
{
    class Robot
    {
    public:
        EGA_ROBOT_DEVICE_MEMBERS
    };
}
`

// fsmWiringUpdate 是没接线的 app/pipeline/update.cpp。
const fsmWiringUpdate = `#include "pipeline.hpp"

namespace ega::app::pipeline
{
    void update(Robot& robot, Context& context)
    {
    }
}
`

// fsmWiringProject 造一个最小的项目：有状态机源文件、动作骨架、应用源文件与配置。
func fsmWiringProject(t *testing.T, section, robot, update string) string {
	t.Helper()
	root := t.TempDir()
	write := func(relative, content string) {
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("创建目录失败: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("写入 %s 失败: %v", relative, err)
		}
	}
	write(ManifestFileName, validManifestSample)
	write("config/fsm/probe.md", string(fsmSource(strings.Join([]string{
		"stateDiagram-v2",
		"    [*] --> idle",
		"    idle --> run",
	}, "\n"))))
	write("app/fsm/probe_actions.hpp", "#pragma once\n")
	write("app/robot.hpp", robot)
	write("app/pipeline/update.cpp", update)
	write("config/targets/robot.yaml", "schema_version: 1\n"+section)
	return root
}

// fsmWiringProblems 校验临时项目，返回全部问题。
func fsmWiringProblems(t *testing.T, root string) []Error {
	t.Helper()
	loaded, err := Load(root, "robot")
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	return append(Validate(loaded), CheckFsmWiring(loaded)...)
}

// fsmProblemTexts 把问题清单拼成一段文本，便于查片段。
func fsmProblemTexts(problems []Error) string {
	texts := make([]string, 0, len(problems))
	for _, problem := range problems {
		texts = append(texts, problem.Path+": "+problem.Message)
	}
	return strings.Join(texts, "\n")
}

func TestCheckFsmWiringReportsMissingLines(t *testing.T) {
	root := fsmWiringProject(t, "fsm:\n  - probe\n", fsmWiringRobot, fsmWiringUpdate)
	texts := fsmProblemTexts(fsmWiringProblems(t, root))
	for _, want := range []string{FsmRobotsInclude, FsmMembersMacro, FsmStepCall} {
		if !strings.Contains(texts, want) {
			t.Errorf("应当报出接线缺失 %q:\n%s", want, texts)
		}
	}
}

func TestCheckFsmWiringAcceptsWiredProject(t *testing.T) {
	robot := strings.Replace(fsmWiringRobot,
		"#include \"generated/device_instances_generated.hpp\"",
		"#include \"generated/device_instances_generated.hpp\"\n"+FsmRobotsInclude, 1)
	robot = strings.Replace(robot, "EGA_ROBOT_DEVICE_MEMBERS",
		"EGA_ROBOT_DEVICE_MEMBERS\n\n        "+FsmMembersMacro, 1)
	update := strings.Replace(fsmWiringUpdate, "    {", "    {\n        "+FsmStepCall, 1)
	root := fsmWiringProject(t, "fsm:\n  - probe\n", robot, update)
	if problems := fsmWiringProblems(t, root); len(problems) > 0 {
		t.Errorf("接齐了就不该有问题:\n%s", fsmProblemTexts(problems))
	}
}

func TestCheckFsmWiringAcceptsStaleLines(t *testing.T) {
	// 配置不再引用状态机，应用侧却还留着接线：聚合头照样生成，
	// 成员宏展开为空、step 空转，编译过得去。
	robot := strings.Replace(fsmWiringRobot,
		"#include \"generated/device_instances_generated.hpp\"",
		"#include \"generated/device_instances_generated.hpp\"\n"+FsmRobotsInclude, 1)
	robot = strings.Replace(robot, "EGA_ROBOT_DEVICE_MEMBERS",
		"EGA_ROBOT_DEVICE_MEMBERS\n\n        "+FsmMembersMacro, 1)
	update := strings.Replace(fsmWiringUpdate, "    {", "    {\n        "+FsmStepCall, 1)
	root := fsmWiringProject(t, "", robot, update)
	if problems := fsmWiringProblems(t, root); len(problems) > 0 {
		t.Errorf("残留接线不算问题:\n%s", fsmProblemTexts(problems))
	}
}

func TestCheckFsmSourceWiringIgnoresMissingActions(t *testing.T) {
	// 生成器用它当闸门：动作类骨架正是它自己要补的东西，不能因此把自己堵死。
	root := fsmWiringProject(t, "fsm:\n  - probe\n", fsmWiringRobot, fsmWiringUpdate)
	if err := os.Remove(filepath.Join(root, "app", "fsm", "probe_actions.hpp")); err != nil {
		t.Fatalf("删除动作骨架失败: %v", err)
	}
	loaded, err := Load(root, "robot")
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	texts := fsmProblemTexts(CheckFsmSourceWiring(loaded))
	if strings.Contains(texts, "动作类骨架不存在") {
		t.Errorf("只查接线三行，不该提动作骨架:\n%s", texts)
	}
	if !strings.Contains(texts, FsmRobotsInclude) {
		t.Errorf("接线缺失还是得报出来:\n%s", texts)
	}
}

func TestCheckFsmWiringReportsMissingActions(t *testing.T) {
	root := fsmWiringProject(t, "fsm:\n  - probe\n", fsmWiringRobot, fsmWiringUpdate)
	if err := os.Remove(filepath.Join(root, "app", "fsm", "probe_actions.hpp")); err != nil {
		t.Fatalf("删除动作骨架失败: %v", err)
	}
	texts := fsmProblemTexts(fsmWiringProblems(t, root))
	if !strings.Contains(texts, "动作类骨架不存在") {
		t.Errorf("应当报出动作骨架缺失:\n%s", texts)
	}
}

func TestCheckFsmWiringSkipsBenchTarget(t *testing.T) {
	// Bench 固件不参与状态机，接线只属于竞赛固件。
	root := fsmWiringProject(t, "", fsmWiringRobot, fsmWiringUpdate)
	source, err := os.ReadFile(filepath.Join(root, "config", "targets", "robot.yaml"))
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	parsed, err := Parse(root, filepath.Join(root, "config", "targets", "robot.yaml"), "bench", source)
	if err != nil {
		t.Fatalf("解析配置失败: %v", err)
	}
	parsed.Variant = VariantBench
	if problems := CheckFsmWiring(parsed); len(problems) > 0 {
		t.Errorf("bench 目标不该报接线问题:\n%s", fsmProblemTexts(problems))
	}
}

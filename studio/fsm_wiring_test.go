package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/config"
)

// 应用侧接线只有三行，工具只动它们；别的内容一个字节都不碰。
//
// 接线是固定的：缺哪行补哪行，已经在位的行不再动。移除状态机引用也不用
// 拆线——聚合头永远生成，那三行留着照样成立。

// wiringRobot 是没接线的 app/robot.hpp。
const wiringRobot = `#pragma once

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

// wiringUpdate 是没接线的 app/pipeline/update.cpp。
const wiringUpdate = `#include "pipeline.hpp"

namespace ega::app::pipeline
{
    void update(Robot& robot, Context& context)
    {
        // 业务逻辑写在这里。
    }
}
`

func TestPatchRobotWiringAddsLines(t *testing.T) {
	patched, err := patchRobotWiring(wiringRobot, config.FsmRobotsInclude)
	if err != nil {
		t.Fatalf("接线失败: %v", err)
	}
	if !strings.Contains(patched, config.FsmRobotsInclude) {
		t.Errorf("缺少聚合头的引用:\n%s", patched)
	}
	if !strings.Contains(patched, config.FsmMembersMacro) {
		t.Errorf("缺少成员宏:\n%s", patched)
	}
	// 聚合头的引用要落在文件级：命名空间之前。
	if strings.Index(patched, config.FsmRobotsInclude) > strings.Index(patched, "namespace ega::app") {
		t.Errorf("聚合头的引用插错位置了:\n%s", patched)
	}
	// 成员宏要落在类里：设备成员宏之后。
	if strings.Index(patched, config.FsmMembersMacro) < strings.Index(patched, "EGA_ROBOT_DEVICE_MEMBERS") {
		t.Errorf("成员宏插错位置了:\n%s", patched)
	}
	if !strings.Contains(patched, "class Robot") {
		t.Errorf("不该动别的内容:\n%s", patched)
	}
}

func TestPatchRobotWiringIsIdempotent(t *testing.T) {
	once, err := patchRobotWiring(wiringRobot, config.FsmRobotsInclude)
	if err != nil {
		t.Fatalf("接线失败: %v", err)
	}
	twice, err := patchRobotWiring(once, config.FsmRobotsInclude)
	if err != nil {
		t.Fatalf("二次接线失败: %v", err)
	}
	if once != twice {
		t.Errorf("二次接线不该再改文件:\n%s", twice)
	}
}

func TestPatchRobotWiringKeepsExistingLines(t *testing.T) {
	// 接线是固定的：拆线不是它的活，聚合头永远存在。
	wired, err := patchRobotWiring(wiringRobot, config.FsmRobotsInclude)
	if err != nil {
		t.Fatalf("接线失败: %v", err)
	}
	again, err := patchRobotWiring(wired, config.FsmRobotsInclude)
	if err != nil {
		t.Fatalf("二次接线失败: %v", err)
	}
	if !strings.Contains(again, config.FsmRobotsInclude) ||
		!strings.Contains(again, config.FsmMembersMacro) {
		t.Errorf("那两行应当一直留着:\n%s", again)
	}
}

func TestPatchRobotWiringReportsMissingAnchor(t *testing.T) {
	// 没有设备成员宏就插不进成员：宁可报错，也不能把文件改坏。
	broken := strings.Replace(wiringRobot, "EGA_ROBOT_DEVICE_MEMBERS", "// 这里没有设备成员宏", 1)
	if _, err := patchRobotWiring(broken, config.FsmRobotsInclude); err == nil {
		t.Error("锚点缺失时应当报错")
	}
}

func TestPatchUpdateWiringAddsStepCall(t *testing.T) {
	patched, err := patchUpdateWiring(wiringUpdate)
	if err != nil {
		t.Fatalf("接线失败: %v", err)
	}
	if !strings.Contains(patched, config.FsmStepCall) {
		t.Errorf("缺少推进调用:\n%s", patched)
	}
	// 推进调用要落在函数体里：业务逻辑之前。
	if strings.Index(patched, config.FsmStepCall) > strings.Index(patched, "// 业务逻辑") {
		t.Errorf("推进调用插错位置了:\n%s", patched)
	}
}

func TestPatchUpdateWiringIsIdempotent(t *testing.T) {
	once, err := patchUpdateWiring(wiringUpdate)
	if err != nil {
		t.Fatalf("接线失败: %v", err)
	}
	twice, err := patchUpdateWiring(once)
	if err != nil {
		t.Fatalf("二次接线失败: %v", err)
	}
	if once != twice {
		t.Errorf("二次接线不该再改文件:\n%s", twice)
	}
}

func TestPatchUpdateWiringKeepsExistingStepCall(t *testing.T) {
	wired, err := patchUpdateWiring(wiringUpdate)
	if err != nil {
		t.Fatalf("接线失败: %v", err)
	}
	again, err := patchUpdateWiring(wired)
	if err != nil {
		t.Fatalf("二次接线失败: %v", err)
	}
	if !strings.Contains(again, config.FsmStepCall) {
		t.Errorf("推进调用应当一直留着:\n%s", again)
	}
	if !strings.Contains(again, "// 业务逻辑") {
		t.Errorf("不该动别的内容:\n%s", again)
	}
}

func TestPatchUpdateWiringReportsMissingFunction(t *testing.T) {
	broken := strings.Replace(wiringUpdate, "void update(", "void advance(", 1)
	if _, err := patchUpdateWiring(broken); err == nil {
		t.Error("找不到 update 函数时应当报错")
	}
}

func TestPatchUpdateWiringRejectsAmbiguousAnchor(t *testing.T) {
	for _, body := range []string{
		"// void update()\nvoid other()\n{\n}\n",
		"void update();\nvoid other()\n{\n}\n",
		"void update() {}\n",
	} {
		if _, err := patchUpdateWiring(body); err == nil {
			t.Errorf("找不到可靠锚点时应保留源文件：%s", body)
		}
	}
}

func TestCustomWiringRequiresVerifiedInclude(t *testing.T) {
	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range config.ScaffoldPaths() {
		write(file, "")
	}
	cfg := &config.Config{Root: root, GeneratedDir: filepath.Join(root, "app", "custom")}
	robot := strings.ReplaceAll(wiringRobot, "generated/", "custom/")
	write(config.FsmRobotHeader, robot)
	write(config.FsmUpdateSource, wiringUpdate)
	if _, err := planFsmWiring(cfg); err == nil || !strings.Contains(err.Error(), config.FsmRobotHeader) {
		t.Fatalf("自定义目录缺少明确的引用，应提示具体文件：%v", err)
	}
	if readFsmTestFile(t, root, config.FsmRobotHeader) != robot || readFsmTestFile(t, root, config.FsmUpdateSource) != wiringUpdate {
		t.Fatal("无法确认引用时不应改动源文件")
	}
	const include = `#include "custom/fsm_robots_generated.hpp"`
	write(config.FsmRobotHeader, include+"\n"+robot)
	for range 2 {
		patches, err := planFsmWiring(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := applyFsmWiring(root, patches); err != nil {
			t.Fatal(err)
		}
	}
	patched := readFsmTestFile(t, root, config.FsmRobotHeader)
	if strings.Count(patched, include) != 1 || strings.Contains(patched, config.FsmRobotsInclude) || strings.Count(patched, config.FsmMembersMacro) != 1 {
		t.Fatalf("不应改动已核对的 include 或重复接线：%s", patched)
	}
}

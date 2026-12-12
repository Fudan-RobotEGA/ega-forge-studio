package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// 识别注释时跳过字符串和字符常量。保留行数，便于在原文中定位插入点。
var cppToken = regexp.MustCompile(`(?s)"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|//[^\n]*|/\*.*?(?:\*/|$)`)

func stripCpp(text string, keepStrings bool) string {
	return cppToken.ReplaceAllStringFunc(text, func(token string) string {
		if keepStrings && token[0] != '/' {
			return token
		}
		return " " + strings.Repeat("\n", strings.Count(token, "\n"))
	})
}

// CppSource 去掉 C/C++ 注释，保留 include 文件名。
func CppSource(text string) string { return stripCpp(text, true) }

// FsmInclude 与新建 robot.hpp 的引用使用同一相对路径。
func FsmInclude(cfg *Config) (string, error) {
	prefix, err := generatedPrefix(cfg, filepath.Join(cfg.Root, FsmRobotHeader))
	if err != nil {
		return "", err
	}
	return `#include "` + prefix + `fsm_robots_generated.hpp"`, nil
}

var (
	fsmIncludeLine   = regexp.MustCompile(`(?m)^[ \t]*#[ \t]*include[ \t]*["<]([^">\r\n]+)[">][ \t\r]*$`)
	fsmMember        = regexp.MustCompile(`\bEGA_ROBOT_FSM_MEMBERS\b`)
	fsmCall          = regexp.MustCompile(`\bfsm\s*::\s*step\s*\(`)
	fsmCanonicalCall = regexp.MustCompile(`\bega\s*::\s*generated\s*::\s*fsm\s*::\s*step\s*\(\s*robot\s*,\s*context\s*,\s*context\s*\.\s*cycle\s*\.\s*dt\s*\)\s*;`)
)

// InspectFsmRobot 同时供 CLI 检查和 Studio 补线使用。若已有其他目标的聚合头，
// 要求用户手工切换，避免把两个同名宏引入同一编译单元。
func InspectFsmRobot(text, include string) (hasInclude, hasMembers bool, err error) {
	for _, match := range fsmIncludeLine.FindAllStringSubmatch(CppSource(text), -1) {
		file := match[1]
		if filepath.Base(file) != "fsm_robots_generated.hpp" {
			continue
		}
		if hasInclude || `#include "`+filepath.ToSlash(filepath.Clean(file))+`"` != include {
			return false, false, fmt.Errorf("%s 的状态机聚合头重复或路径不符，请核对 %s", FsmRobotHeader, include)
		}
		hasInclude = true
	}
	members := fsmMember.FindAllStringIndex(stripCpp(text, false), 2)
	if len(members) > 1 {
		return false, false, fmt.Errorf("%s 存在重复的 %s", FsmRobotHeader, FsmMembersMacro)
	}
	return hasInclude, len(members) == 1, nil
}

// InspectFsmStep 对注释、换行和空白不敏感。若已有非标准调用，禁止再插入一次。
func InspectFsmStep(text string) (bool, error) {
	code := stripCpp(text, false)
	switch len(fsmCall.FindAllStringIndex(code, 2)) {
	case 0:
		return false, nil
	case 1:
		if fsmCanonicalCall.MatchString(code) {
			return true, nil
		}
	}
	return false, fmt.Errorf("%s 已有重复或非标准的状态机推进调用，请手工核对 %s", FsmUpdateSource, FsmStepCall)
}

// CheckFsmSourceWiring 用于生成前检查，尚不存在的应用文件由脚手架补齐。
func CheckFsmSourceWiring(cfg *Config) []Error { return checkWiring(cfg, false) }

// CheckFsmWiring 用于验收磁盘上的完整接线，包括应用源文件及动作骨架。
func CheckFsmWiring(cfg *Config) []Error { return checkWiring(cfg, true) }

func checkWiring(cfg *Config, complete bool) []Error {
	if cfg.IsBench() || len(cfg.FsmNames()) == 0 {
		return nil
	}
	var problems []Error
	read := func(file string) (string, bool) {
		if err := CheckProjectPath(cfg.Root, file); err != nil {
			add(&problems, "fsm", err.Error())
			return "", false
		}
		data, err := os.ReadFile(filepath.Join(cfg.Root, file))
		if err != nil && (complete || !os.IsNotExist(err)) {
			add(&problems, "fsm", "读取 "+file+" 失败："+err.Error())
		}
		return string(data), err == nil
	}
	if robot, ok := read(FsmRobotHeader); ok {
		include, err := FsmInclude(cfg)
		if err != nil {
			add(&problems, "fsm", err.Error())
		} else if header, members, err := InspectFsmRobot(robot, include); err != nil {
			add(&problems, "fsm", err.Error())
		} else {
			if !header {
				add(&problems, "fsm", FsmRobotHeader+" 缺少 "+include)
			}
			if !members {
				add(&problems, "fsm", FsmRobotHeader+" 缺少 "+FsmMembersMacro)
			}
		}
	}
	if update, ok := read(FsmUpdateSource); ok {
		if present, err := InspectFsmStep(update); err != nil {
			add(&problems, "fsm", err.Error())
		} else if !present {
			add(&problems, "fsm", FsmUpdateSource+" 缺少 "+FsmStepCall)
		}
	}
	if complete {
		for _, name := range cfg.FsmNames() {
			if !ValidFsmName(name) {
				continue
			}
			file := "app/fsm/" + name + "_actions.hpp"
			if err := CheckProjectPath(cfg.Root, file); err != nil {
				add(&problems, "fsm."+name, err.Error())
			} else if info, err := os.Stat(FsmActionsPath(cfg.Root, name)); err != nil || !info.Mode().IsRegular() {
				add(&problems, "fsm."+name, "动作类骨架不存在: "+file)
			}
		}
	}
	return problems
}

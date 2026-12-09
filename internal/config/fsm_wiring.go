package config

import (
	"os"
	"path/filepath"
	"strings"
)

// CheckFsmWiring 校验配置与固件接线对不对得上。
//
// 引用了状态机就得有那三行：聚合头的 include、成员宏、推进调用。少了哪一行，
// 状态机就静静待着不跑——固件照编照跑，看起来一切正常。
//
// 一个状态机都不剩时接线留着不碍事：聚合头永远生成，成员宏展开为空、
// step() 是空转，三行还是那三行。
//
// 它不进 Validate：生成器要先跑才补得出接线，混在一起会把自己堵死。
func CheckFsmWiring(config *Config) []Error {
	problems := CheckFsmSourceWiring(config)
	// Bench 固件不参与状态机，接线只属于竞赛固件。
	if config.Target != "robot" {
		return problems
	}
	if len(config.FsmNames()) == 0 {
		return problems
	}
	for _, name := range config.FsmNames() {
		if _, statErr := os.Stat(FsmActionsPath(config.Root, name)); statErr != nil {
			problems = append(problems, Error{
				Path: "fsm." + name,
				Message: "动作类骨架不存在: " +
					filepath.ToSlash(filepath.Join("app", FsmDirectory, name+"_actions.hpp")),
			})
		}
	}
	return problems
}

// CheckFsmSourceWiring 只查应用源文件里的那三行。
//
// 生成器用它当闸门：接线还没补上就别生成。动作类骨架不归它管——骨架正是
// 生成器自己要补的东西，先查它会把自己堵死。
func CheckFsmSourceWiring(config *Config) []Error {
	problems := make([]Error, 0, 4)
	// Bench 固件不参与状态机，接线只属于竞赛固件。
	if config.Target != "robot" {
		return problems
	}
	names := config.FsmNames()
	if len(names) == 0 {
		return problems
	}
	robotSource, robotErr := os.ReadFile(filepath.Join(config.Root, filepath.FromSlash(FsmRobotHeader)))
	updateSource, updateErr := os.ReadFile(filepath.Join(config.Root, filepath.FromSlash(FsmUpdateSource)))
	// 应用文件还不存在时没什么可查：脚手架会先生成它们。
	if robotErr != nil {
		return problems
	}
	if !strings.Contains(string(robotSource), FsmRobotsInclude) {
		problems = append(problems, Error{
			Path:    "fsm",
			Message: FsmRobotHeader + " 里没有 " + FsmRobotsInclude + "，状态机不会被推进；加这一行",
		})
	}
	if !strings.Contains(string(robotSource), FsmMembersMacro) {
		problems = append(problems, Error{
			Path:    "fsm",
			Message: FsmRobotHeader + " 里没有 " + FsmMembersMacro + "，状态机没有成员；加这一行",
		})
	}
	if updateErr == nil && !strings.Contains(string(updateSource), FsmStepCall) {
		problems = append(problems, Error{
			Path: "fsm",
			Message: FsmUpdateSource + " 里没有状态机推进调用，状态机不会被推进；加一行 " +
				FsmStepCall,
		})
	}
	return problems
}

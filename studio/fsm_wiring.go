package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
)

// 应用侧的状态机接线只有三行，增删状态机只改聚合头，这三行永远不变：
//
//	app/robot.hpp            #include "generated/fsm_robots_generated.hpp"
//	app/robot.hpp            EGA_ROBOT_FSM_MEMBERS
//	app/pipeline/update.cpp  ega::generated::fsm::step(robot, context, context.cycle.dt);
//
// 聚合头永远生成：一个状态机都没有时它是空壳（成员宏为空、step 空转），
// 三行照样成立。所以接线只补不删——移除引用不用碰应用源文件。
//
// 工具只在用户显式增删引用时动它们；config generate（CMake 自动调用）不碰用户源文件。

// fsmWiringPatch 是一次接线改动：两个文件的新正文。
type fsmWiringPatch struct {
	robot  string
	update string
}

// planFsmWiring 算出应用侧接线的新正文，不写盘。
//
// 接线是固定的：三行缺哪行补哪行，已经在位的行一个字节都不动。
//
// 锚点找不到就整体放弃：宁可让用户手工加那三行，也不能把文件改坏。
func planFsmWiring(cfg *config.Config) (fsmWiringPatch, error) {
	root := cfg.Root
	for _, file := range []string{config.FsmRobotHeader, config.FsmUpdateSource} {
		if err := config.CheckProjectPath(root, file); err != nil {
			return fsmWiringPatch{}, err
		}
	}
	robot, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(config.FsmRobotHeader)))
	if err != nil {
		return fsmWiringPatch{}, errors.New("读取 " + config.FsmRobotHeader + " 失败: " + err.Error())
	}
	update, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(config.FsmUpdateSource)))
	if err != nil {
		return fsmWiringPatch{}, errors.New("读取 " + config.FsmUpdateSource + " 失败: " + err.Error())
	}
	patchHeader := patchRobotWiring
	if dir := config.GeneratedDir(cfg); filepath.Clean(dir) != filepath.Join(root, "app", "generated") {
		// 自定义目录只接受源码中已经明确指向该目标的相对引用，不能猜测编译器的搜索路径。
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			return fsmWiringPatch{}, err
		}
		item := config.TargetManifest{Variant: cfg.ResolvedVariant(), GeneratedDir: filepath.ToSlash(rel)}
		if err := config.CheckGeneratedIncludes(root, item); err != nil {
			return fsmWiringPatch{}, err
		}
		if err := config.CheckScaffoldIncludes(root); err != nil {
			return fsmWiringPatch{}, err
		}
		header, err := filepath.Rel(filepath.Join(root, "app"), filepath.Join(dir, "fsm_robots_generated.hpp"))
		if err != nil {
			return fsmWiringPatch{}, err
		}
		include := `#include "` + filepath.ToSlash(header) + `"`
		if !fsmHasLine(string(robot), include) {
			return fsmWiringPatch{}, errors.New("自定义生成目录的引用路径无法确认，请手动核对 " + config.FsmRobotHeader + " 中的 " + include)
		}
		patchHeader = patchRobotMembers
	}
	patchedRobot, err := patchHeader(string(robot))
	if err != nil {
		return fsmWiringPatch{}, err
	}
	patchedUpdate, err := patchUpdateWiring(string(update))
	if err != nil {
		return fsmWiringPatch{}, err
	}
	return fsmWiringPatch{robot: patchedRobot, update: patchedUpdate}, nil
}

// applyFsmWiring 把算好的接线写盘；正文没变的文件不碰。
func applyFsmWiring(root string, patch fsmWiringPatch) error {
	robotPath := filepath.Join(root, filepath.FromSlash(config.FsmRobotHeader))
	current, err := os.ReadFile(robotPath)
	if err != nil {
		return errors.New("读取 " + config.FsmRobotHeader + " 失败: " + err.Error())
	}
	if string(current) != patch.robot {
		if err := os.WriteFile(robotPath, []byte(patch.robot), 0o644); err != nil {
			return errors.New("写入 " + config.FsmRobotHeader + " 失败: " + err.Error())
		}
	}
	updatePath := filepath.Join(root, filepath.FromSlash(config.FsmUpdateSource))
	current, err = os.ReadFile(updatePath)
	if err != nil {
		return errors.New("读取 " + config.FsmUpdateSource + " 失败: " + err.Error())
	}
	if string(current) != patch.update {
		if err := os.WriteFile(updatePath, []byte(patch.update), 0o644); err != nil {
			return errors.New("写入 " + config.FsmUpdateSource + " 失败: " + err.Error())
		}
	}
	return nil
}

// syncFsmWiring 按配置的引用同步应用侧的三行接线。
//
// 必须在生成之后调用：生成会顺带补齐缺失的应用文件，接线才有地方插。
func syncFsmWiring(cfg *config.Config) error {
	if cfg.IsBench() {
		return errors.New("Bench 目标不支持状态机接线")
	}
	patch, err := planFsmWiring(cfg)
	if err != nil {
		return err
	}
	return applyFsmWiring(cfg.Root, patch)
}

// patchRobotWiring 维护 app/robot.hpp 里的两行接线。
func patchRobotWiring(text string) (string, error) {
	if !fsmHasLine(text, config.FsmRobotsInclude) {
		anchor, ok := fsmLastIncludeBeforeNamespace(text)
		if !ok {
			return "", errors.New(config.FsmRobotHeader +
				" 里找不到 #include 行，插不进聚合头的引用；请手工加一行 " +
				config.FsmRobotsInclude)
		}
		inserted, err := fsmInsertAfter(text, anchor, config.FsmRobotsInclude)
		if err != nil {
			return "", err
		}
		text = inserted
	}
	return patchRobotMembers(text)
}

func patchRobotMembers(text string) (string, error) {
	if fsmHasLine(text, config.FsmMembersMacro) {
		return text, nil
	}
	inserted, err := fsmInsertAfter(text, "EGA_ROBOT_DEVICE_MEMBERS", config.FsmMembersMacro)
	if err != nil {
		return "", errors.New(config.FsmRobotHeader +
			" 里找不到 EGA_ROBOT_DEVICE_MEMBERS，插不进状态机成员；请手工加一行 " +
			config.FsmMembersMacro)
	}
	return inserted, nil
}

// patchUpdateWiring 维护 app/pipeline/update.cpp 里的推进调用。
func patchUpdateWiring(text string) (string, error) {
	if fsmHasLine(text, config.FsmStepCall) {
		return text, nil
	}
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		code, _, _ := strings.Cut(line, "//")
		code = strings.TrimSpace(code)
		if !strings.HasPrefix(code, "void update(") || strings.ContainsAny(code, ";}") {
			continue
		}
		// 函数体的开括号紧跟在签名后面，可能同一行，也可能另起一行。
		body := index
		if !strings.HasSuffix(code, "{") {
			body = -1
			for scan := index + 1; scan < len(lines); scan++ {
				next, _, _ := strings.Cut(lines[scan], "//")
				if strings.TrimSpace(next) == "" {
					continue
				}
				if strings.TrimSpace(next) == "{" {
					body = scan
				}
				break
			}
		}
		if body < 0 {
			return "", errors.New(config.FsmUpdateSource +
				" 里 update 函数的函数体找不到，插不进状态机推进调用；请手工加一行 " +
				config.FsmStepCall)
		}
		inserted := make([]string, 0, len(lines)+1)
		inserted = append(inserted, lines[:body+1]...)
		inserted = append(inserted, config.FsmStepCall)
		inserted = append(inserted, lines[body+1:]...)
		return strings.Join(inserted, "\n"), nil
	}
	return "", errors.New(config.FsmUpdateSource +
		" 里找不到 update 函数，插不进状态机推进调用；请手工加一行 " + config.FsmStepCall)
}

// fsmLineEqual 比较两行是不是同一行（忽略首尾空白）。
func fsmLineEqual(left, right string) bool {
	return strings.TrimSpace(left) == strings.TrimSpace(right)
}

// fsmHasLine 报告正文里有没有这一行。
func fsmHasLine(text, line string) bool {
	for _, current := range strings.Split(text, "\n") {
		if fsmLineEqual(current, line) {
			return true
		}
	}
	return false
}

// fsmInsertAfter 在锚点行之后插入一行。锚点找不到就报错，一个字都不动。
func fsmInsertAfter(text, anchor, line string) (string, error) {
	lines := strings.Split(text, "\n")
	for index, current := range lines {
		if !fsmLineEqual(current, anchor) {
			continue
		}
		inserted := make([]string, 0, len(lines)+1)
		inserted = append(inserted, lines[:index+1]...)
		inserted = append(inserted, line)
		inserted = append(inserted, lines[index+1:]...)
		return strings.Join(inserted, "\n"), nil
	}
	return "", errors.New("找不到锚点: " + anchor)
}

// fsmLastIncludeBeforeNamespace 找出命名空间之前的最后一条 #include，
// 聚合头的引用插在它后面。
func fsmLastIncludeBeforeNamespace(text string) (string, bool) {
	anchor := ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "namespace ") {
			break
		}
		if strings.HasPrefix(trimmed, "#include ") {
			anchor = trimmed
		}
	}
	return anchor, anchor != ""
}

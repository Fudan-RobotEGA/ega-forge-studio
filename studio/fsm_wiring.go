package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"egaforge/studio/internal/config"
)

// 仅为已有源码规划插入；缺失文件由生成器按目标路径新建。确认绑定原文及补丁。
type fsmWiringPatch struct {
	file, before, after string
}

func planFsmWiring(cfg *config.Config) ([]fsmWiringPatch, error) {
	include, err := config.FsmInclude(cfg)
	if err != nil {
		return nil, err
	}
	var patches []fsmWiringPatch
	for _, file := range []string{config.FsmRobotHeader, config.FsmUpdateSource} {
		if err := config.CheckProjectPath(cfg.Root, file); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(filepath.Join(cfg.Root, file))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		before := string(data)
		var after string
		if file == config.FsmRobotHeader {
			after, err = patchRobotWiring(before, include)
		} else {
			after, err = patchUpdateWiring(before)
		}
		if err != nil {
			return nil, err
		}
		if after != before {
			patches = append(patches, fsmWiringPatch{file, before, after})
		}
	}
	return patches, nil
}

// 补丁只插入完整行，展示新增行和它前面的一行以便确认插入位置。
func (p fsmWiringPatch) preview() string {
	var b strings.Builder
	fmt.Fprintf(&b, "将修改 %s：", p.file)
	old := strings.Split(p.before, "\n")
	i := 0
	for n, line := range strings.Split(p.after, "\n") {
		if i < len(old) && line == old[i] {
			i++
			continue
		}
		if i > 0 {
			fmt.Fprintf(&b, "\n  %s", old[i-1])
		}
		fmt.Fprintf(&b, "\n+ %d: %s", n+1, line)
	}
	return b.String()
}

func applyFsmWiring(root string, patches []fsmWiringPatch) error {
	// 先重新核对整组文件，避免以预览时的旧内容覆盖外部修改。
	for _, p := range patches {
		if err := config.CheckProjectPath(root, p.file); err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(root, p.file))
		if err != nil {
			return err
		}
		if string(data) != p.before {
			return fmt.Errorf("%s 已变更，请重新确认接线", p.file)
		}
	}
	for _, p := range patches {
		if err := os.WriteFile(filepath.Join(root, p.file), []byte(p.after), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func insertWiringLine(text string, index int, line string) string {
	lines := strings.Split(text, "\n")
	if strings.Contains(text, "\r\n") && index+1 < len(lines) {
		line += "\r"
	}
	return strings.Join(slices.Insert(lines, index+1, line), "\n")
}

func indent(line string) string { return line[:len(line)-len(strings.TrimLeft(line, " \t"))] }

func patchRobotWiring(text, include string) (string, error) {
	header, members, err := config.InspectFsmRobot(text, include)
	if err != nil {
		return "", err
	}
	if !header {
		if include != config.FsmRobotsInclude {
			return "", errors.New("请在 " + config.FsmRobotHeader + " 中核对自定义目录引用：" + include)
		}
		anchor := -1
		for i, line := range strings.Split(config.CppSource(text), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "namespace ") {
				break
			}
			if strings.HasPrefix(line, "#include ") {
				anchor = i
			}
		}
		if anchor < 0 {
			return "", errors.New(config.FsmRobotHeader + " 找不到 #include 行，请手工加入 " + include)
		}
		text = insertWiringLine(text, anchor, include)
	}
	if members {
		return text, nil
	}
	for i, line := range strings.Split(config.CppSource(text), "\n") {
		if strings.TrimSpace(line) == "EGA_ROBOT_DEVICE_MEMBERS" {
			return insertWiringLine(text, i, indent(line)+config.FsmMembersMacro), nil
		}
	}
	return "", errors.New(config.FsmRobotHeader + " 找不到 EGA_ROBOT_DEVICE_MEMBERS，请手工加入 " + config.FsmMembersMacro)
}

var updateSignature = regexp.MustCompile(`^void\s+update\s*\(\s*Robot\s*&\s*robot\s*,\s*Context\s*&\s*context\s*\)\s*\{?$`)

func patchUpdateWiring(text string) (string, error) {
	if present, err := config.InspectFsmStep(text); err != nil || present {
		return text, err
	}
	lines := strings.Split(config.CppSource(text), "\n")
	for i, line := range lines {
		code := strings.TrimSpace(line)
		if !updateSignature.MatchString(code) {
			continue
		}
		if !strings.HasSuffix(code, "{") {
			i++
			for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
				i++
			}
			if i >= len(lines) || strings.TrimSpace(lines[i]) != "{" {
				break
			}
		}
		return insertWiringLine(text, i, indent(line)+"    "+config.FsmStepCall), nil
	}
	return "", errors.New(config.FsmUpdateSource + " 找不到可确认的 update 函数体，请手工加入 " + config.FsmStepCall)
}

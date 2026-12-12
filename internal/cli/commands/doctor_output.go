package commands

import (
	"fmt"
	"io"
	"strings"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/doctor"
)

const doctorSeparator = "──────────────────────────────────────────────────"

type doctorPrinter struct {
	w               io.Writer
	verbose         bool
	multipleTargets bool
	hints           map[string]bool
}

func (p doctorPrinter) row(status doctor.Status, name, result string) {
	first, rest, more := strings.Cut(result, "\n")
	fmt.Fprintln(p.w, "  "+utils.FormatCheck(string(status), name, first))
	if more {
		p.detail(rest)
	}
}

func (p doctorPrinter) codeRow(status doctor.Status, target, name, result string) {
	if p.multipleTargets && target != "" {
		result = target + "：" + result
	}
	p.row(status, name, result)
}

func (p doctorPrinter) detail(text string) {
	for _, line := range strings.Split(text, "\n") {
		fmt.Fprintln(p.w, "           "+line)
	}
}

func (p doctorPrinter) hint(text string) {
	if text == "" || p.hints[text] {
		return
	}
	p.detail("建议：" + text)
	p.hints[text] = true
}

func printDoctorHumanReport(w io.Writer, report doctorJSONReport, envOnly, verbose bool) {
	p := doctorPrinter{w: w, verbose: verbose, hints: make(map[string]bool)}
	fmt.Fprintln(w, "EGA Doctor")
	fmt.Fprintln(w, doctorSeparator)
	project := report.Project
	if project != nil {
		if project.Name != "" {
			fmt.Fprintf(w, "项目：%s (%s)\nForge 版本：%s\n", project.Name, project.Type, project.Version)
		}
		if project.Root != "" {
			fmt.Fprintln(w, "路径："+project.Root)
		}
		var selected []string
		for _, t := range project.InspectedTargets {
			selected = append(selected, t.Name+"（"+doctor.VariantLabel(t)+"）")
		}
		p.multipleTargets = len(selected) > 1
		if len(selected) > 0 {
			fmt.Fprintln(w, "配置与代码检查目标："+strings.Join(selected, "、"))
		}
	} else if !envOnly {
		fmt.Fprintln(w, "未检测到 EGA-Forge 工程，仅检查开发环境。")
	}
	if report.ToolchainReport != nil {
		p.environment(report)
	}
	if project != nil {
		p.project(project)
	}
	s := report.Summary
	fmt.Fprintln(w, "\n"+doctorSeparator)
	fmt.Fprintf(w, "诊断完成：%d 个错误，%d 个警告，%d 项跳过\n", s.Errors, s.Warnings, s.Skipped)
}

func (p doctorPrinter) environment(report doctorJSONReport) {
	fmt.Fprintln(p.w, "\n开发环境")
	for _, tool := range report.Tools {
		status, result := doctor.OK, tool.Version
		if result == "" {
			result = "版本未知"
		}
		if tool.State != utils.ToolStateOK {
			status = doctor.Warn
			if tool.Required {
				status = doctor.Error
			}
			if tool.State == utils.ToolStateOutdated {
				result += "（需 >= " + tool.MinVersion + "）"
			} else if tool.Required {
				result = "未安装"
			} else {
				result = "未安装（可选）"
			}
		}
		name := tool.Label
		if name == "" {
			name = tool.Name
		}
		p.row(status, name, result)
		if p.verbose && tool.Path != "" {
			p.detail("路径：" + tool.Path)
		}
	}
	cli := report.CLI
	p.row(cli.Status, "EGA-CLI", strings.TrimPrefix(cli.Message, "ega "))
	if p.verbose && cli.Path != "" {
		p.detail("路径：" + cli.Path)
	}
	p.hint(cli.Hint)
	for _, hint := range report.InstallHints {
		p.detail("安装建议（" + hint.Scope + "）：")
		for _, cmd := range hint.Commands {
			p.detail("  " + cmd)
		}
	}
}

func (p doctorPrinter) project(r *doctor.Report) {
	groups := make(map[string][]doctor.Check)
	for _, item := range r.Checks {
		groups[item.Group] = append(groups[item.Group], item)
	}
	for _, group := range []struct{ key, title string }{
		{"manifest", "项目清单"}, {"layout", "工程结构"}, {"targets", "构建目标"},
		{"config", "YAML 配置"}, {"code", "代码一致性"}, {"sync", "战队文件同步"},
	} {
		items := groups[group.key]
		if len(items) == 0 {
			continue
		}
		fmt.Fprintln(p.w, "\n"+group.title)
		if group.key == "sync" && items[0].ID != "sync.skipped" {
			p.syncRules(r, items[0].ID == "sync.valid")
		}
		// 检查器按目标依次产生生成文件和覆盖项，只合并同一目标中的同类项。
		for len(items) > 0 {
			first := items[0]
			kind, _, _ := strings.Cut(first.ID, ".")
			n := 1
			if kind == "generated" || kind == "override" {
				for n < len(items) && items[n].Target == first.Target && strings.HasPrefix(items[n].ID, kind+".") {
					n++
				}
			}
			switch kind {
			case "generated":
				p.generated(items[:n], r.MatchedFiles[first.Target])
			case "override":
				p.overrides(items[:n])
			default:
				p.check(r, first)
			}
			items = items[n:]
		}
	}
}

func (p doctorPrinter) check(r *doctor.Report, c doctor.Check) {
	label, result, location := c.Target, c.Message, c.Path
	switch c.ID {
	case "manifest.valid":
		p.row(c.Status, c.Path, "清单有效")
		p.row(c.Status, "manifest_version", fmt.Sprint(r.ManifestVersion))
		p.row(c.Status, "默认目标", r.Default)
		return
	case "manifest.cli", "manifest.cli_too_old":
		label, location = "min_cli", ""
	case "layout.framework":
		label, result = "框架目录与文件", "完整"
	case "layout.scaffold_missing", "layout.scaffold_invalid":
		label = "应用脚手架"
	case "layout.file_missing":
		label = "框架文件"
	case "layout.directory_missing":
		label = "框架目录"
	case "project.not_found":
		label, location = "工程定位", ""
	case "project.legacy":
		label, location = "旧版工程", ""
	case "target.valid":
		if !p.verbose {
			location = ""
		}
	case "config.valid":
		result, location = c.Path, ""
	case "fsm.valid", "fsm.skipped", "fsm.wiring_missing":
		label = "状态机"
	case "fsm.actions_missing":
		label = "状态机动作类"
	case "robot.safety_missing":
		label = "Robot 安全接口"
	case "sync.valid":
		return // 已按规则类型列出统计。
	}
	if label == "" {
		label, location = location, ""
	}
	if label == "" {
		label = "检查结果"
	}
	if c.Group == "code" {
		p.codeRow(c.Status, c.Target, label, result)
	} else {
		p.row(c.Status, label, result)
	}
	if location != "" {
		p.detail("位置：" + location)
	}
	p.hint(c.Hint)
}

func (p doctorPrinter) generated(items []doctor.Check, matched []string) {
	first := items[0]
	status := first.Status
	for _, item := range items[1:] {
		if item.Status == doctor.Error {
			status = doctor.Error
			break
		}
		if item.Status == doctor.Warn && status == doctor.OK {
			status = doctor.Warn
		}
	}
	result := first.Message
	if len(items) > 1 {
		result = fmt.Sprintf("%d 处差异", len(items))
	} else if status == doctor.OK && len(matched) > 0 {
		result = fmt.Sprintf("%d 个文件与配置一致", len(matched))
	}
	p.codeRow(status, first.Target, "生成文件", result)
	if len(items) > 1 {
		for _, item := range items {
			p.detail(item.Path + "：" + item.Message)
		}
	} else if status != doctor.OK && first.Path != "" {
		p.detail("位置：" + first.Path)
	}
	if p.verbose {
		for _, path := range matched {
			p.detail(path + "：一致")
		}
	}
	for _, item := range items {
		if item.Hint != "" {
			p.hint(item.Hint)
			break
		}
	}
}

func (p doctorPrinter) overrides(items []doctor.Check) {
	status, applied := doctor.OK, 0
	for _, item := range items {
		switch item.Status {
		case doctor.OK:
			applied++
		case doctor.Error:
			status = doctor.Error
		case doctor.Warn:
			if status == doctor.OK {
				status = doctor.Warn
			}
		}
	}
	result := fmt.Sprintf("%d 项与 YAML 配置一致", applied)
	if status == doctor.Error {
		result = fmt.Sprintf("%d 处错误", len(items)-applied)
	} else if status == doctor.Warn {
		if applied == 0 {
			result = fmt.Sprintf("%d 项待确认", len(items))
		} else {
			result += fmt.Sprintf("，%d 项待确认", len(items)-applied)
		}
	}
	p.codeRow(status, items[0].Target, "CubeMX 生成代码", result)
	for _, item := range items {
		if p.verbose || item.Status != doctor.OK {
			p.detail(item.Path + "：" + item.Message)
		}
	}
	for _, item := range items {
		if item.Hint != "" {
			p.hint(item.Hint)
			break
		}
	}
}

func (p doctorPrinter) syncRules(r *doctor.Report, valid bool) {
	show := func(label string, paths []string) {
		if valid {
			p.row(doctor.OK, label, syncPathSummary(paths))
			if p.verbose {
				for _, path := range paths {
					p.detail(path)
				}
			}
			return
		}
		if p.verbose && len(paths) > 0 {
			fmt.Fprintln(p.w, "  "+label+"：")
			for _, path := range paths {
				fmt.Fprintln(p.w, "    "+path)
			}
		}
	}
	show("战队统一管理", r.Sync.Managed)
	show("同步时排除", r.Sync.Exclude)
}

// 按清单声明统计，通配符可能匹配多个文件，单独列出。
func syncPathSummary(paths []string) string {
	if len(paths) == 0 {
		return "无"
	}
	var dirs, files, patterns int
	for _, path := range paths {
		switch {
		case strings.ContainsAny(path, "*?["):
			patterns++
		case strings.HasSuffix(path, "/"):
			dirs++
		default:
			files++
		}
	}
	var parts []string
	if dirs > 0 {
		parts = append(parts, fmt.Sprintf("%d 个文件夹", dirs))
	}
	if files > 0 {
		parts = append(parts, fmt.Sprintf("%d 个文件", files))
	}
	if patterns > 0 {
		parts = append(parts, fmt.Sprintf("%d 条通配符规则", patterns))
	}
	return strings.Join(parts, "、")
}

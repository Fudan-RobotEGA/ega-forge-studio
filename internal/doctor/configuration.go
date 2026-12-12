package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
)

func (r *Report) configuration(m *config.Manifest, t target) {
	var cfg *config.Config
	if !t.readable {
		r.add("config", Skip, "config.skipped", t.Name, t.Config, "配置文件不可用", "")
	} else {
		loaded, err := config.LoadFromManifest(m, t.Name)
		if err != nil {
			r.add("config", Error, "config.invalid", t.Name, t.Config, err.Error(), "检查 YAML 语法")
		} else if problems := config.Validate(loaded); len(problems) > 0 {
			for _, p := range problems {
				r.add("config", Error, "config.invalid", t.Name, t.Config, p.Error(), "按字段提示修改配置")
			}
		} else {
			cfg = loaded
			r.add("config", OK, "config.valid", t.Name, t.Config, "目标配置有效", "")
		}
	}
	if cfg == nil {
		r.add("code", Skip, "code.skipped", t.Name, "", "目标配置不可用，跳过代码一致性检查", "")
		return
	}
	generate := "ega config generate " + t.Name
	if !t.safe {
		generate = "先修正 generated_dir"
		r.add("code", Skip, "generated.skipped", t.Name, t.GeneratedDir, "生成目录检查未通过", "")
	} else {
		r.generated(cfg, t.GeneratedDir, generate)
	}
	if !cfg.IsBench() {
		r.checkRobotSafetyInterface(t.Name)
	}
	if cfg.IsBench() {
		r.add("code", Skip, "fsm.skipped", t.Name, "", "Bench 数据采集固件不使用状态机", "")
	} else if len(cfg.FsmNames()) > 0 {
		before := len(r.Checks)
		for _, problem := range config.CheckFsmSourceWiring(cfg) {
			r.add("code", Error, "fsm.wiring_missing", t.Name, problem.Path, problem.Message, "按提示补齐状态机的头文件引用、成员声明或更新调用")
		}
		wiringChecked := isFile(filepath.Join(r.Root, config.FsmRobotHeader)) && isFile(filepath.Join(r.Root, config.FsmUpdateSource))
		if !wiringChecked && before == len(r.Checks) {
			r.add("code", Skip, "fsm.skipped", t.Name, "", "应用脚手架尚未补齐，跳过状态机接线检查", "")
		}
		for _, name := range cfg.FsmNames() {
			header := config.FsmActionsPath(cfg.Root, name)
			for _, file := range []string{header, strings.TrimSuffix(header, ".hpp") + ".cpp"} {
				if !isFile(file) {
					r.add("code", Warn, "fsm.actions_missing", t.Name, r.relative(file), "待补齐状态机动作类", generate)
				}
			}
		}
		if before == len(r.Checks) && wiringChecked {
			r.add("code", OK, "fsm.valid", t.Name, "", "应用代码已声明状态机并调用更新函数", "")
		}
	}
	r.overrides(cfg)
}

func (r *Report) relative(file string) string {
	rel, err := filepath.Rel(r.Root, file)
	if err != nil {
		return file
	}
	return filepath.ToSlash(rel)
}

// checkRobotSafetyInterface 检查竞赛固件的 app/robot.hpp 是否具备 v0.3.1+ 生成代码所需的安全接口声明。
func (r *Report) checkRobotSafetyInterface(targetName string) {
	robotPath := filepath.Join(r.Root, filepath.FromSlash(config.FsmRobotHeader))
	data, err := os.ReadFile(robotPath)
	if err != nil {
		return
	}
	text := string(data)
	if !strings.Contains(text, "safety_output") || !strings.Contains(text, "output_allowed") {
		r.add("code", Error, "robot.safety_missing", targetName, config.FsmRobotHeader,
			"app/robot.hpp 缺少 v0.3.1+ 安全接口声明（FaultState / safety_output / output_allowed 等），与新版生成代码不兼容",
			"对照 EGA-Forge v0.5.0 的 app/robot.hpp 补齐安全状态与方法声明后再编译")
	}
}

func (r *Report) generated(cfg *config.Config, dir, hint string) {
	// Bench 按需生成；目录不存在或为空时跳过，已有产物仍逐项检查。
	entries, err := os.ReadDir(config.GeneratedDir(cfg))
	if cfg.IsBench() && (os.IsNotExist(err) || err == nil && len(entries) == 0) {
		r.add("code", Skip, "generated.skipped", cfg.Target, dir, "Bench 按需生成，暂无生成文件", "")
		return
	}
	if os.IsNotExist(err) {
		r.add("code", Warn, "generated.missing", cfg.Target, dir, "尚未生成此目标的文件", hint)
		return
	}
	result, err := config.CheckGenerated(cfg)
	if err != nil {
		r.add("code", Error, "generated.failed", cfg.Target, dir, err.Error(), "检查配置与文件权限")
		return
	}
	if r.MatchedFiles == nil {
		r.MatchedFiles = make(map[string][]string)
	}
	if result.Valid {
		r.add("code", OK, "generated.valid", cfg.Target, dir, "生成文件与配置一致", "")
	}
	messages := map[string]string{"missing": "缺少生成文件", "different": "生成内容与配置不同", "stale": "存在残留文件，生成时将清理，请先确认文件用途"}
	for _, file := range result.Files {
		if file.Status == "ok" {
			r.MatchedFiles[cfg.Target] = append(r.MatchedFiles[cfg.Target], r.relative(file.Path))
		} else {
			r.add("code", Warn, "generated."+file.Status, cfg.Target, r.relative(file.Path), messages[file.Status], hint)
		}
	}
}

func (r *Report) overrides(cfg *config.Config) {
	if problems := config.CheckOverrides(cfg); len(problems) > 0 {
		for _, p := range problems {
			r.add("code", Error, "override.invalid", cfg.Target, "overrides", p, "核对覆盖项与实际源文件")
		}
		return
	}
	for _, item := range config.OverrideStatuses(cfg) {
		if item.Applied {
			r.add("code", OK, "override.applied", cfg.Target, item.File, item.Name+" = "+item.Current+"，与 YAML 配置一致", "")
			continue
		}
		id, msg := "override.different", "当前值与声明值、基准值均不同"
		if item.AtBase {
			id, msg = "override.pending", "仍为 CubeMX 原始值"
		}
		r.add("code", Warn, id, cfg.Target, item.File, fmt.Sprintf("%s %s：%s → %s", item.Name, msg, item.Current, item.Declared), "ega config override-check "+cfg.Target)
	}
}

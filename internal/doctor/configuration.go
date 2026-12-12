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

func (r *Report) generated(cfg *config.Config, dir, hint string) {
	if _, err := os.Stat(config.GeneratedDir(cfg)); os.IsNotExist(err) {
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

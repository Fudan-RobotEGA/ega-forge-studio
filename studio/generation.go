package main

import (
	"crypto/sha256"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
)

type generationPlan struct {
	warnings     []string
	confirmation string
	cleanup      []string
	patches      []fsmWiringPatch
	wiringErr    error
	skipScaffold bool
}

// checkGeneration 供配置和状态机编辑共用。每次保存（包括确认后）都重新检查影响范围。
func checkGeneration(m *config.Manifest, cfg *config.Config, confirmation string) (*generationPlan, error) {
	item, err := m.Target(cfg.Target)
	if err != nil {
		return nil, err
	}
	if err := config.CheckGenerationPaths(cfg); err != nil {
		return nil, err
	}
	dir := path.Clean(item.GeneratedDir)
	var shared, sharedConfig []string
	for _, name := range m.TargetNames() {
		if name == cfg.Target {
			continue
		}
		other := m.Targets.Items[name]
		if strings.EqualFold(dir, path.Clean(other.GeneratedDir)) {
			shared = append(shared, name)
		}
		if strings.EqualFold(path.Clean(item.Config), path.Clean(other.Config)) {
			sharedConfig = append(sharedConfig, name)
		}
	}

	var warnings, risks []string
	if len(sharedConfig) > 0 {
		warnings = append(warnings, fmt.Sprintf("目标 %s 也使用 %s，本次只生成 %s。", strings.Join(sharedConfig, "、"), item.Config, cfg.Target))
	}
	if len(shared) > 0 {
		risks = append(risks, fmt.Sprintf("生成 %s 会覆盖目录 %s 中的产物，共用该目录的目标有 %s。", cfg.Target, dir, strings.Join(shared, "、")))
	}
	stale, err := config.StaleGeneratedFiles(cfg)
	if err != nil {
		return nil, err
	}
	if len(stale) > 0 {
		files := make([]string, 0, len(stale))
		for _, file := range stale {
			files = append(files, path.Join(dir, filepath.Base(file)))
		}
		risks = append(risks, "生成时会删除以下文件：\n"+strings.Join(files, "\n"))
	}
	plan := &generationPlan{cleanup: stale}
	if err := config.CheckGeneratedIncludes(m.Root, item); err != nil {
		warnings = append(warnings, fmt.Sprintf("请核对自定义生成目录 %s 与源码引用：%v", dir, err))
		if !cfg.IsBench() {
			plan.skipScaffold = true
			plan.wiringErr = fmt.Errorf("请核对 %s 及其他源码的生成目录：%w", config.FsmRobotHeader, err)
			if err := config.CheckScaffoldIncludes(cfg.Root); err != nil {
				warnings = append(warnings, "目录存在冲突，暂不补齐脚手架。"+err.Error())
			}
		}
	} else if !cfg.IsBench() && len(cfg.FsmNames()) > 0 {
		plan.patches, plan.wiringErr = planFsmWiring(cfg)
		for _, patch := range plan.patches {
			risks = append(risks, patch.preview())
		}
	}
	if len(risks) > 0 {
		// 工程、目标或清理范围变化时，旧确认不能授权新的删除操作。
		scope := []string{m.Root, cfg.Target, item.Config, item.ResolvedVariant(), dir}
		scope = append(scope, shared...)
		scope = append(scope, stale...)
		for _, patch := range plan.patches {
			scope = append(scope, patch.file, patch.before, patch.after)
		}
		token := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(scope, "\x00"))))
		if confirmation != token {
			return &generationPlan{warnings: append(risks, warnings...), confirmation: token}, nil
		}
	}
	plan.warnings = warnings
	return plan, nil
}

// generateTarget 只更新当前目标。自定义目录与默认模板不兼容时不补写应用代码。
func (p *generationPlan) generateTarget(cfg *config.Config) (config.GenerateResult, error, error) {
	generated, err := config.GenerateWithCleanup(cfg, !p.skipScaffold, p.cleanup)
	if err == nil && p.skipScaffold {
		// 动作骨架不依赖默认生成目录，仍需为新状态机补齐，已有用户实现保留。
		generated.Scaffolded, err = config.ScaffoldFsmActions(cfg.Root, cfg.FsmMachines())
	}
	if err != nil || p.wiringErr != nil {
		return generated, err, p.wiringErr
	}
	if err := applyFsmWiring(cfg.Root, p.patches); err != nil {
		return generated, nil, err
	}
	if problems := config.CheckFsmWiring(cfg); len(problems) > 0 {
		return generated, nil, problems[0]
	}
	return generated, nil, nil
}

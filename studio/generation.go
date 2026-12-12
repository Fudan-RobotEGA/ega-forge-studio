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
}

// checkGeneration 供配置和状态机编辑共用。每次保存（包括确认后）都重新检查影响范围。
func checkGeneration(m *config.Manifest, cfg *config.Config, confirmation string) (*generationPlan, error) {
	item, err := m.Target(cfg.Target)
	if err != nil {
		return nil, err
	}
	if err := config.CheckGeneratedDir(m, item); err != nil {
		return nil, err
	}
	if err := config.CheckScaffoldPaths(cfg); err != nil {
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
	if err := config.CheckGeneratedIncludes(m.Root, item); err != nil {
		warnings = append(warnings, fmt.Sprintf("请核对自定义生成目录 %s 与源码引用：%v", dir, err))
	}
	if !cfg.IsBench() && dir != "app/generated" {
		if err := config.CheckScaffoldIncludes(cfg.Root); err != nil {
			warnings = append(warnings, "无法自动补齐脚手架，请手动核对。"+err.Error())
		}
	}
	if len(risks) > 0 {
		// 工程、目标或清理范围变化时，旧确认不能授权新的删除操作。
		scope := []string{m.Root, cfg.Target, item.Config, item.ResolvedVariant(), dir}
		scope = append(scope, shared...)
		scope = append(scope, stale...)
		token := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(scope, "\x00"))))
		if confirmation != token {
			return &generationPlan{warnings: append(risks, warnings...), confirmation: token}, nil
		}
	}
	return &generationPlan{warnings: warnings, cleanup: stale}, nil
}

// generateTarget 只更新当前目标。自定义目录与默认模板不兼容时不补写应用代码。
func (p *generationPlan) generateTarget(cfg *config.Config, wire bool) (config.GenerateResult, error, error) {
	scaffold := !cfg.IsBench()
	if scaffold && config.GeneratedDir(cfg) != filepath.Join(cfg.Root, "app", "generated") {
		scaffold = config.CheckScaffoldIncludes(cfg.Root) == nil
	}
	generated, err := config.GenerateWithCleanup(cfg, scaffold, p.cleanup)
	if err == nil && !scaffold && !cfg.IsBench() {
		// 动作骨架不依赖默认生成目录，仍需为新状态机补齐，已有用户实现保留。
		generated.Scaffolded, err = config.ScaffoldFsmActions(cfg.Root, cfg.FsmMachines())
	}
	if err != nil || !wire || cfg.IsBench() {
		return generated, err, nil
	}
	return generated, nil, syncFsmWiring(cfg)
}

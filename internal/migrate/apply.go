package migrate

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/syncrules"
)

// ApplyResult 记录一次迁移执行后的实际变更统计。
type ApplyResult struct {
	RemovedCount    int
	RenamedCount    int
	SyncedUpdated   int
	SyncedUnchanged int
	RewrittenFiles  int
	GeneratedOK     bool
	GenerateWarning string
}

// Apply 按 Plan 执行原地迁移：写入 egaproject.toml、清理旧残留、同步新版框架文件、
// 精确改写业务代码中的 _ega/ #include，并尝试刷新默认目标的生成代码。
func Apply(plan *Plan, upstreamRoot string) (*ApplyResult, error) {
	if plan == nil {
		return nil, fmt.Errorf("迁移计划为空")
	}
	if strings.TrimSpace(upstreamRoot) == "" {
		return nil, fmt.Errorf("缺少上游目标版本源码目录")
	}
	result := &ApplyResult{}

	// 1. 写入 egaproject.toml
	manifestPath := config.ManifestPath(plan.Root)
	if err := os.WriteFile(manifestPath, []byte(plan.ManifestContent), 0o644); err != nil {
		return result, fmt.Errorf("写入 %s 失败: %w", config.ManifestFileName, err)
	}

	// 2. 重命名旧版目标配置文件（如 test.yaml -> bench.yaml）
	for _, pair := range plan.Renames {
		src, err := safeProjectPath(plan.Root, pair.From)
		if err != nil {
			return result, err
		}
		dst, err := safeProjectPath(plan.Root, pair.To)
		if err != nil {
			return result, err
		}
		if _, err := os.Lstat(dst); err == nil {
			return result, fmt.Errorf("目标文件已存在，无法将 %s 重命名为 %s", pair.From, pair.To)
		}
		if err := os.Rename(src, dst); err != nil {
			return result, fmt.Errorf("重命名 %s → %s 失败: %w", pair.From, pair.To, err)
		}
		result.RenamedCount++
	}

	// 3. 清理旧版框架残留路径（严格限制在工程根目录内）
	for _, rel := range plan.RemovePaths {
		target, err := safeProjectPath(plan.Root, rel)
		if err != nil {
			return result, err
		}
		if _, statErr := os.Lstat(target); os.IsNotExist(statErr) {
			continue
		}
		if err := os.RemoveAll(target); err != nil {
			return result, fmt.Errorf("清理旧路径 %s 失败: %w", rel, err)
		}
		result.RemovedCount++
	}
	// 若 bench/scenarios/ 清理完官方场景后变为空目录，顺手删掉空目录。
	removeDirIfEmpty(filepath.Join(plan.Root, "bench", "scenarios"))

	// 3. 按新清单的 [sync].managed 从上游目录同步全部新版框架文件
	managedRules, err := syncrules.Compile(plan.ManagedPaths)
	if err != nil {
		return result, fmt.Errorf("编译同步规则失败: %w", err)
	}
	updated, unchanged, err := syncFromUpstream(plan.Root, upstreamRoot, managedRules)
	if err != nil {
		return result, err
	}
	result.SyncedUpdated = updated
	result.SyncedUnchanged = unchanged

	// 4. 精确替换业务源码中的 #include "_ega/..." -> #include "_egadapter/..."
	rewritten, err := applyIncludeRewrites(plan.Root, plan.IncludeRewrites)
	if err != nil {
		return result, err
	}
	result.RewrittenFiles = rewritten

	// 5. 尝试刷新默认目标的生成代码（若旧 YAML 与新版 schema 有字段差异，不中止迁移，留给 doctor 提示）
	if cfg, loadErr := config.Load(plan.Root, plan.DefaultTarget); loadErr != nil {
		result.GenerateWarning = fmt.Sprintf("加载默认目标 %s 配置失败（请按下方 doctor 报告修正后执行 ega config generate）：%v", plan.DefaultTarget, loadErr)
	} else if _, genErr := config.Generate(cfg, true); genErr != nil {
		result.GenerateWarning = fmt.Sprintf("自动生成默认目标 %s 代码未完成（请按下方 doctor 报告修正后执行 ega config generate）：%v", plan.DefaultTarget, genErr)
	} else {
		result.GeneratedOK = true
	}

	return result, nil
}

func safeProjectPath(root, rel string) (string, error) {
	cleaned := filepath.Clean(filepath.FromSlash(strings.TrimSuffix(rel, "/")))
	if !filepath.IsLocal(cleaned) || cleaned == "." {
		return "", fmt.Errorf("非法迁移路径（超出工程根目录）：%s", rel)
	}
	if strings.EqualFold(cleaned, ".git") || strings.HasPrefix(strings.ToLower(cleaned), ".git"+string(filepath.Separator)) {
		return "", fmt.Errorf("禁止修改 .git 目录：%s", rel)
	}
	return filepath.Join(root, cleaned), nil
}

func removeDirIfEmpty(dir string) {
	entries, err := os.ReadDir(dir)
	if err == nil && len(entries) == 0 {
		_ = os.Remove(dir)
	}
}

func syncFromUpstream(dstRoot, srcRoot string, managed []syncrules.Rule) (updated, unchanged int, err error) {
	err = filepath.WalkDir(srcRoot, func(srcPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		rel, relErr := filepath.Rel(srcRoot, srcPath)
		if relErr != nil {
			return relErr
		}
		repoRel := filepath.ToSlash(rel)
		matched := false
		for _, rule := range managed {
			if rule.Matches(repoRel) {
				matched = true
				break
			}
		}
		if !matched {
			return nil
		}
		dstPath, pathErr := safeProjectPath(dstRoot, repoRel)
		if pathErr != nil {
			return pathErr
		}
		data, readErr := os.ReadFile(srcPath)
		if readErr != nil {
			return readErr
		}
		if existing, existErr := os.ReadFile(dstPath); existErr == nil && bytes.Equal(existing, data) {
			unchanged++
			return nil
		}
		info, infoErr := entry.Info()
		mode := fs.FileMode(0o644)
		if infoErr == nil {
			mode = info.Mode().Perm()
		}
		if mkErr := os.MkdirAll(filepath.Dir(dstPath), 0o755); mkErr != nil {
			return mkErr
		}
		if writeErr := os.WriteFile(dstPath, data, mode); writeErr != nil {
			return writeErr
		}
		updated++
		return nil
	})
	return updated, unchanged, err
}

func applyIncludeRewrites(root string, rewrites []IncludeRewrite) (int, error) {
	if len(rewrites) == 0 {
		return 0, nil
	}
	seen := make(map[string]bool, len(rewrites))
	count := 0
	for _, rw := range rewrites {
		if seen[rw.Path] {
			continue
		}
		seen[rw.Path] = true
		full, err := safeProjectPath(root, rw.Path)
		if err != nil {
			return count, err
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return count, err
		}
		updated := legacyIncludePattern.ReplaceAll(data, []byte("${1}_egadapter/${2}"))
		if !bytes.Equal(data, updated) {
			info, statErr := os.Stat(full)
			mode := fs.FileMode(0o644)
			if statErr == nil {
				mode = info.Mode().Perm()
			}
			if err := os.WriteFile(full, updated, mode); err != nil {
				return count, err
			}
			count++
		}
	}
	return count, nil
}

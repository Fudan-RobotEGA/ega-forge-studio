package doctor

import (
	"io/fs"
	"path"
	"path/filepath"
	"strings"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/syncrules"
)

func (r *Report) syncRules(s config.SyncManifest) {
	before := len(r.Checks)
	compile := func(field string, values []string) []syncrules.Rule {
		seen := map[string]bool{}
		var rules []syncrules.Rule
		for _, raw := range values {
			rule, ok, err := syncrules.CompileOne(raw)
			if err != nil {
				r.add("sync", Error, "sync.invalid", "", field, err.Error(), "检查路径规则语法")
				continue
			}
			if !ok {
				continue
			}
			key := path.Clean(rule.Raw)
			if strings.HasSuffix(rule.Raw, "/") {
				key += "/**"
			}
			if seen[key] {
				r.add("sync", Warn, "sync.duplicate", "", field, "重复规则："+rule.Raw, "删除多余规则")
				continue
			}
			seen[key] = true
			// 即使通配符尚未匹配任何文件，固定前缀也必须安全。
			prefix := path.Clean(rule.Raw)
			if i := strings.IndexAny(prefix, "*?["); i >= 0 {
				prefix = path.Dir(prefix[:i])
			}
			if prefix != "." {
				if err := config.CheckProjectPath(r.Root, prefix); err != nil {
					r.add("sync", Error, "sync.unsafe", "", rule.Raw, err.Error(), "检查同步路径")
					continue
				}
			}
			rules = append(rules, rule)
		}
		return rules
	}
	managed := compile("sync.managed", s.Managed)
	exclude := compile("sync.exclude", s.Exclude)
	compile("sync.merge", s.Merge)
	if len(managed) == 0 && len(exclude) == 0 {
		if before == len(r.Checks) {
			r.add("sync", Skip, "sync.skipped", "", "", "未指定由战队统一管理的文件或文件夹", "")
		}
		return
	}
	hits, excluded := make([]bool, len(managed)), make([]bool, len(exclude))
	business := map[string]bool{}
	// 只进入同步规则可能命中的顶层目录，避免扫描 build/ 等无关目录。
	top := map[string]bool{}
	wildcard := false
	for _, rule := range managed {
		first, _, _ := strings.Cut(path.Clean(rule.Raw), "/")
		top[first] = true
		wildcard = wildcard || strings.ContainsAny(first, "*?[")
	}
	// 单次遍历检查通配规则和排除范围，不通过 Git 枚举文件，不跟随符号链接。
	err := filepath.WalkDir(r.Root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if file == r.Root {
			return nil
		}
		if entry.Name() == ".git" || (!wildcard && filepath.Dir(file) == r.Root && !top[entry.Name()]) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		rel := r.relative(file)
		matched := false
		for i, rule := range managed {
			if rule.Matches(rel) {
				hits[i], matched = true, true
			}
		}
		if !matched {
			return nil
		}
		skip := false
		for i, rule := range exclude {
			if rule.Matches(rel) {
				excluded[i], skip = true, true
			}
		}
		if skip {
			return nil
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			r.add("sync", Error, "sync.unsafe", "", rel, "待同步的文件或文件夹包含符号链接", "排除此路径或改用普通文件")
		}
		for _, dir := range []string{"app/", "bench/", "config/targets/", "config/fsm/"} {
			if strings.HasPrefix(rel, dir) && !business[dir] {
				business[dir] = true
				r.add("sync", Warn, "sync.business", "", dir, "战队同步范围包含项目业务文件，例如 "+rel, "检查 managed 与 exclude，避免覆盖业务代码")
			}
		}
		return nil
	})
	if err != nil {
		r.add("sync", Error, "sync.scan_failed", "", "", err.Error(), "检查目录权限")
		return
	}
	for i, rule := range managed {
		present := hits[i]
		if !rule.HasGlob && strings.HasSuffix(rule.Raw, "/") {
			present = isDir(filepath.Join(r.Root, rule.Raw))
		}
		if !present {
			r.add("sync", Warn, "sync.managed_missing", "", rule.Raw, "本地未找到要同步的文件或文件夹", "检查 sync.managed 和工程文件")
		}
	}
	for i, rule := range exclude {
		if !excluded[i] {
			r.add("sync", Warn, "sync.exclude_unmatched", "", rule.Raw, "要排除的内容未匹配到任何待同步文件", "检查 sync.exclude")
		}
	}
	if before == len(r.Checks) {
		r.add("sync", OK, "sync.valid", "", "", "战队统一管理的文件和文件夹均已在本地找到", "")
	}
}

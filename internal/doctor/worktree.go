package doctor

import (
	"context"
	"strings"
	"time"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/probe"
	"egaforge/studio/internal/syncrules"
)

// Worktree 只统计当前工程目录，受管文件按清单规则减去排除项。
type Worktree struct {
	Branch  string   `json:"branch"`
	Changed int      `json:"changed"`
	Managed []string `json:"managed"`
}

// InspectWorktree 是可选的 Git 探测，独立于离线且无外部工具依赖的 Inspect。
func InspectWorktree(root string, rules config.SyncManifest) *Worktree {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	git := func(args ...string) (string, error) {
		cmd := probe.Command(ctx, "git", append([]string{"--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)...)
		cmd.Dir = root
		out, err := cmd.Output()
		return string(out), err
	}
	prefix, err := git("rev-parse", "--show-prefix")
	if err != nil {
		return nil
	}
	if strings.TrimSpace(prefix) != "" {
		// 临时副本可能位于其他仓库忽略的目录，避免展示父仓库的分支和“干净”状态。
		if _, err := git("check-ignore", "-q", "--", "."); err == nil {
			return nil
		}
	}
	status, err := git("status", "--porcelain=v1", "-bz", "--no-renames", "--ignore-submodules=all", "-uall", "--", ".")
	if err != nil {
		return nil
	}
	return parseWorktree(strings.TrimRight(prefix, "\r\n"), status, rules)
}

func parseWorktree(prefix, status string, rules config.SyncManifest) *Worktree {
	branch, entries, ok := strings.Cut(status, "\x00")
	if !ok || !strings.HasPrefix(branch, "## ") {
		return nil
	}
	branch, _, _ = strings.Cut(branch[3:], "...")
	info := &Worktree{Branch: branch}
	managed, mErr := syncrules.Compile(rules.Managed)
	exclude, eErr := syncrules.Compile(rules.Exclude)
	matches := func(name string, list []syncrules.Rule) bool {
		for _, rule := range list {
			if rule.Matches(name) {
				return true
			}
		}
		return false
	}
	for entry := range strings.SplitSeq(entries, "\x00") {
		if len(entry) < 4 {
			continue
		}
		name, ok := strings.CutPrefix(entry[3:], prefix)
		if !ok {
			continue
		}
		info.Changed++
		if mErr == nil && eErr == nil && matches(name, managed) && !matches(name, exclude) {
			info.Managed = append(info.Managed, name)
		}
	}
	return info
}

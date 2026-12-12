package update

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"egaforge/studio/internal/probe"
)

// StableTags 与 sync 共用同一组稳定标签，保留远端实际标签名（可能没有 v 前缀）。
func StableTags(root, url string, timeout time.Duration) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := probe.Command(ctx, "git", "ls-remote", "--tags", "--refs", "--", url)
	cmd.Dir = root
	ssh := os.Getenv("GIT_SSH_COMMAND")
	if ssh == "" {
		ssh = "ssh"
	}
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_SSH_COMMAND="+ssh+" -o BatchMode=yes")
	// Studio 从工程外查询公开 HTTPS 仓库，避免读取工程内的 Git 传输配置。
	if root == "" {
		cmd.Dir = os.TempDir()
		cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=https")
	}
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if msg := strings.TrimSpace(string(exitErr.Stderr)); msg != "" {
				return nil, errors.New(msg)
			}
		}
		return nil, errors.New("无法读取上游仓库的版本标签，请检查 Git、网络和仓库地址")
	}
	var tags []string
	for line := range strings.SplitSeq(string(data), "\n") {
		_, tag, ok := strings.Cut(strings.TrimSpace(line), "\trefs/tags/")
		if !ok {
			continue
		}
		if _, err := NormalizeReleaseTag(tag); err == nil {
			tags = append(tags, tag)
		}
	}
	slices.SortFunc(tags, func(a, b string) int { cmp, _ := CompareSemver(a, b); return cmp })
	return tags, nil
}

func LatestStableTag(root, url string, timeout time.Duration) (string, error) {
	tags, err := StableTags(root, url, timeout)
	if err != nil || len(tags) == 0 {
		return "", err
	}
	return tags[len(tags)-1], nil
}

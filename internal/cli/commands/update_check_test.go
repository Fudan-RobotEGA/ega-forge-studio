package commands

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"egaforge/studio/internal/config"
)

func writeTestProjectManifest(t *testing.T, projectType, forgeVersion, upstream string) string {
	t.Helper()
	root := t.TempDir()
	content := `manifest_version = 1
[project]
name = "demo"
type = "` + projectType + `"
[forge]
version = "` + forgeVersion + `"
min_cli = "0.6.0"
upstream = "` + upstream + `"
[targets]
default = "robot"
[targets.robot]
config = "config/targets/robot.yaml"
generated_dir = "app/generated"
preset = "release"
`
	if err := os.WriteFile(filepath.Join(root, config.ManifestFileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestNotifyFromCacheWithoutNetwork(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)
	upstream := "https://github.com/Fudan-RobotEGA/EGA-Forge"
	project := writeTestProjectManifest(t, config.ProjectTypeRobot, "0.5.0", upstream)

	cacheFile, err := updateCheckCacheFile(home)
	if err != nil {
		t.Fatal(err)
	}
	writeUpdateCheckState(cacheFile, updateCheckState{
		CLI: updateCheckEntry{CheckedAt: now.Add(-1 * time.Hour).UnixMilli(), Latest: "v0.6.2"},
		Forge: map[string]updateCheckEntry{
			upstream: {CheckedAt: now.Add(-1 * time.Hour).UnixMilli(), Latest: "v0.6.0"},
		},
	})

	var stderr bytes.Buffer
	spawned := false
	NotifyAndRefreshUpdates(UpdateCheckOptions{
		CLIVersion:  "0.6.1",
		ProjectRoot: project,
		HomeDir:     home,
		Stderr:      &stderr,
		Now:         func() time.Time { return now },
		Spawn: func(_ []string) error {
			spawned = true
			return nil
		},
	})
	if spawned {
		t.Fatal("缓存未过期时不应拉起后台进程")
	}
	out := stderr.String()
	if !strings.Contains(out, "EGA-CLI 有新版本 v0.6.2（当前 0.6.1），可运行 ega update 更新。") {
		t.Fatalf("缺少 CLI 更新提示：%q", out)
	}
	if !strings.Contains(out, "EGA-Forge 有新版本 v0.6.0（当前 0.5.0），可运行 ega sync 更新（建议先提交或备份本地代码）。") {
		t.Fatalf("缺少 Forge 更新提示：%q", out)
	}
}

func TestNotifySkipsDevCLIAndForgeTemplateRepo(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)
	upstream := "https://github.com/Fudan-RobotEGA/EGA-Forge"
	forgeRepo := writeTestProjectManifest(t, config.ProjectTypeForge, "0.5.0", upstream)

	cacheFile, _ := updateCheckCacheFile(home)
	writeUpdateCheckState(cacheFile, updateCheckState{
		CLI: updateCheckEntry{CheckedAt: now.Add(-48 * time.Hour).UnixMilli(), Latest: "v9.9.9"},
		Forge: map[string]updateCheckEntry{
			upstream: {CheckedAt: now.Add(-48 * time.Hour).UnixMilli(), Latest: "v9.9.9"},
		},
	})

	var stderr bytes.Buffer
	spawned := false
	NotifyAndRefreshUpdates(UpdateCheckOptions{
		CLIVersion:  "0.6.1-dev",
		ProjectRoot: forgeRepo,
		HomeDir:     home,
		Stderr:      &stderr,
		Now:         func() time.Time { return now },
		Spawn: func(_ []string) error {
			spawned = true
			return nil
		},
	})
	if spawned {
		t.Fatal("开发版 CLI 且在 forge 模板仓内不应拉起后台刷新")
	}
	if stderr.Len() != 0 {
		t.Fatalf("不应输出任何提示，实际：%q", stderr.String())
	}
}

func TestNotifySpawnsDetachedRefreshWithCooldown(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)
	upstream := "https://github.com/Fudan-RobotEGA/EGA-Forge"
	project := writeTestProjectManifest(t, config.ProjectTypeRobot, "0.5.0", upstream)

	var spawnCalls [][]string
	opts := UpdateCheckOptions{
		CLIVersion:  "0.6.1",
		ProjectRoot: project,
		HomeDir:     home,
		Stderr:      &bytes.Buffer{},
		Now:         func() time.Time { return now },
		Spawn: func(args []string) error {
			spawnCalls = append(spawnCalls, append([]string(nil), args...))
			return nil
		},
	}

	NotifyAndRefreshUpdates(opts)
	if len(spawnCalls) != 1 {
		t.Fatalf("首次过期应拉起 1 次后台检查，实际 %d", len(spawnCalls))
	}
	joined := strings.Join(spawnCalls[0], " ")
	if !strings.Contains(joined, backgroundUpdateCheckCmdName) || !strings.Contains(joined, "--cli") || !strings.Contains(joined, "--forge-upstream "+upstream) {
		t.Fatalf("后台检查参数异常：%v", spawnCalls[0])
	}

	// 1 分钟冷却期内再次调用不应重复拉起。
	opts.Now = func() time.Time { return now.Add(30 * time.Second) }
	NotifyAndRefreshUpdates(opts)
	if len(spawnCalls) != 1 {
		t.Fatalf("冷却期内不应重复拉起，实际 %d", len(spawnCalls))
	}

	// 超过 1 分钟且仍未写回结果时允许再次拉起。
	opts.Now = func() time.Time { return now.Add(2 * time.Minute) }
	NotifyAndRefreshUpdates(opts)
	if len(spawnCalls) != 2 {
		t.Fatalf("超过冷却期后应允许重试拉起，实际 %d", len(spawnCalls))
	}
}

func TestBackgroundCheckFailureBackoffAndRecordRefresh(t *testing.T) {
	home := t.TempDir()
	now := time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)
	upstream := "https://github.com/Fudan-RobotEGA/EGA-Forge"
	project := writeTestProjectManifest(t, config.ProjectTypeRobot, "0.5.0", upstream)

	// 模拟赛场断网：后台检查失败写入 6 小时冷却。
	runBackgroundUpdateCheck(backgroundCheckRequest{
		HomeDir:       home,
		CheckCLI:      true,
		ForgeUpstream: upstream,
		ForgeRoot:     project,
		Now:           func() time.Time { return now },
		ResolveCLI:    func(time.Duration) (string, error) { return "", errors.New("offline") },
		ResolveForge:  func(string, string, time.Duration) (string, error) { return "", errors.New("offline") },
	})

	spawned := false
	NotifyAndRefreshUpdates(UpdateCheckOptions{
		CLIVersion:  "0.6.1",
		ProjectRoot: project,
		HomeDir:     home,
		Stderr:      &bytes.Buffer{},
		Now:         func() time.Time { return now.Add(3 * time.Hour) },
		Spawn: func(_ []string) error {
			spawned = true
			return nil
		},
	})
	if spawned {
		t.Fatal("失败冷却期（6h）内不应再次拉起后台检查")
	}

	// 顺手刷新缓存（模拟 ega update 与 ega sync 成功执行）。
	RecordCLILatestVersion(home, "v0.6.1")
	RecordForgeLatestVersion(home, upstream, "v0.5.0")

	var stderr bytes.Buffer
	NotifyAndRefreshUpdates(UpdateCheckOptions{
		CLIVersion:  "0.6.1",
		ProjectRoot: project,
		HomeDir:     home,
		Stderr:      &stderr,
		Now:         func() time.Time { return time.Now() },
		Spawn: func(_ []string) error {
			spawned = true
			return nil
		},
	})
	if spawned || stderr.Len() != 0 {
		t.Fatalf("刷新缓存到当前版本后不应再提示或拉起检查：spawned=%v, stderr=%q", spawned, stderr.String())
	}
}

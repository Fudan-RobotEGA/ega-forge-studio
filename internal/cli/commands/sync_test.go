package commands

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/update"
)

func initSyncTestGitEnv(t *testing.T) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_AUTHOR_NAME", "EGA Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "EGA Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func gitIn(t *testing.T, directory string, arguments ...string) string {
	t.Helper()
	prefix := []string{"-c", "core.autocrlf=false", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}
	command := exec.Command("git", append(prefix, arguments...)...)
	command.Dir = directory
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		t.Fatalf("git %v 失败: %v\n%s%s", arguments, err, stdout.String(), stderr.String())
	}
	return strings.TrimSpace(stdout.String())
}

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func manifestWithUpstream(projectType, version, upstream string, exclude []string) string {
	excludeList := "[]"
	if len(exclude) > 0 {
		quoted := make([]string, 0, len(exclude))
		for _, e := range exclude {
			quoted = append(quoted, fmt.Sprintf("%q", e))
		}
		excludeList = "[" + strings.Join(quoted, ", ") + "]"
	}
	return fmt.Sprintf(`# 业务车清单
manifest_version = 1

[project]
name = "HeroBot"
type = %q

[forge]
version = %q
min_cli = "0.4.0"
upstream = %q

[sync]
managed = [
    "_egadapter/",
    "CMakeLists.txt",
]
exclude = %s

[targets]
default = "robot"

[targets.robot]
variant = "competition"
config = "config/targets/robot.yaml"
generated_dir = "app/generated/"
preset = "arm-release"
`, projectType, version, filepath.ToSlash(upstream), excludeList)
}

// newSyncFixture 创建一个本地上游模板仓（带 v0.1.0 和 v0.2.0）和一个独立的业务车仓库（停在 0.1.0）。
func newSyncFixture(t *testing.T, projectType string, exclude []string) (project, upstream string) {
	t.Helper()
	initSyncTestGitEnv(t)
	base := t.TempDir()

	// 上游模板仓库
	upstream = filepath.Join(base, "upstream")
	if err := os.MkdirAll(upstream, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, upstream, "init", "--quiet")
	writeTestFile(t, upstream, "_egadapter/core.hpp", "// v0.1.0\n")
	writeTestFile(t, upstream, "_egadapter/legacy.hpp", "// will be removed in v0.2.0\n")
	writeTestFile(t, upstream, "_egadapter/custom.hpp", "// upstream v0.1.0\n")
	writeTestFile(t, upstream, "CMakeLists.txt", "# cmake v0.1.0\n")
	writeTestFile(t, upstream, "app/main.cpp", "// upstream template app\n")
	gitIn(t, upstream, "add", ".")
	gitIn(t, upstream, "commit", "--quiet", "-m", "v0.1.0")
	gitIn(t, upstream, "tag", "v0.1.0")

	// 上游发布 v0.2.0：更新 core.hpp、custom.hpp、CMakeLists.txt，删除 legacy.hpp，新增 new_driver.hpp
	writeTestFile(t, upstream, "_egadapter/core.hpp", "// v0.2.0\n")
	writeTestFile(t, upstream, "_egadapter/custom.hpp", "// upstream v0.2.0\n")
	writeTestFile(t, upstream, "_egadapter/new_driver.hpp", "// new in v0.2.0\n")
	if err := os.Remove(filepath.Join(upstream, "_egadapter", "legacy.hpp")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, upstream, "CMakeLists.txt", "# cmake v0.2.0\n")
	writeTestFile(t, upstream, "app/main.cpp", "// upstream v0.2.0 app should not overwrite robot\n")
	gitIn(t, upstream, "add", "-A")
	gitIn(t, upstream, "commit", "--quiet", "-m", "v0.2.0")
	gitIn(t, upstream, "tag", "v0.2.0")

	// 本地业务车仓库（与上游无关历史）
	project = filepath.Join(base, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, project, "init", "--quiet")
	writeTestFile(t, project, "egaproject.toml", manifestWithUpstream(projectType, "0.1.0", upstream, exclude))
	writeTestFile(t, project, "_egadapter/core.hpp", "// v0.1.0\n")
	writeTestFile(t, project, "_egadapter/legacy.hpp", "// will be removed in v0.2.0\n")
	writeTestFile(t, project, "_egadapter/custom.hpp", "// robot custom override\n")
	writeTestFile(t, project, "CMakeLists.txt", "# cmake v0.1.0\n")
	writeTestFile(t, project, "app/main.cpp", "// robot business code\n")
	gitIn(t, project, "add", ".")
	gitIn(t, project, "commit", "--quiet", "-m", "init robot")
	return project, upstream
}

func TestParseVersionTag(t *testing.T) {
	cases := []struct {
		value               string
		ok                  bool
		major, minor, patch int
	}{
		{"v0.5.0", true, 0, 5, 0},
		{"0.5.0", true, 0, 5, 0},
		{"v1.2.3-rc1", false, 0, 0, 0},
		{"release", false, 0, 0, 0},
	}
	for _, tc := range cases {
		tag, ok := parseVersionTag(tc.value)
		if ok != tc.ok {
			t.Fatalf("%s: ok = %v, 期望 %v", tc.value, ok, tc.ok)
		}
		if ok && (tag.major != tc.major || tag.minor != tc.minor || tag.patch != tc.patch) {
			t.Fatalf("%s: 解析成 %d.%d.%d", tc.value, tag.major, tag.minor, tag.patch)
		}
	}
	if compareVersionTags(versionTag{major: 0, minor: 10, patch: 0}, versionTag{major: 0, minor: 9, patch: 9}) <= 0 {
		t.Fatal("0.10.0 应大于 0.9.9")
	}
}

func TestSyncManagedPathsAndExclude(t *testing.T) {
	project, _ := newSyncFixture(t, config.ProjectTypeRobot, []string{"_egadapter/custom.hpp"})
	// 业务目录存在未提交修改，不应阻塞 sync。
	writeTestFile(t, project, "app/main.cpp", "// robot dirty business edit\n")

	cmd := NewSyncCommand(&utils.Options{Root: project})
	cmd.SetArgs([]string{"--yes"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("ega sync 失败: %v", err)
	}

	if got := readTestFile(t, project, "_egadapter/core.hpp"); got != "// v0.2.0\n" {
		t.Fatalf("受管文件未更新: %q", got)
	}
	if got := readTestFile(t, project, "_egadapter/new_driver.hpp"); got != "// new in v0.2.0\n" {
		t.Fatalf("上游新增文件未同步: %q", got)
	}
	if _, err := os.Stat(filepath.Join(project, "_egadapter", "legacy.hpp")); !os.IsNotExist(err) {
		t.Fatalf("上游已删除的旧文件应被清理")
	}
	if got := readTestFile(t, project, "CMakeLists.txt"); got != "# cmake v0.2.0\n" {
		t.Fatalf("受管单文件未更新: %q", got)
	}
	if got := readTestFile(t, project, "_egadapter/custom.hpp"); got != "// robot custom override\n" {
		t.Fatalf("exclude 豁免文件不应被覆盖，实际: %q", got)
	}
	if got := readTestFile(t, project, "app/main.cpp"); got != "// robot dirty business edit\n" {
		t.Fatalf("业务目录不应被触碰，实际: %q", got)
	}
	manifest, err := config.LoadManifest(project)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Forge.Version != "0.2.0" {
		t.Fatalf("[forge].version 应更新为 0.2.0，实际 %q", manifest.Forge.Version)
	}
	if !strings.Contains(readTestFile(t, project, "egaproject.toml"), "# 业务车清单") {
		t.Fatal("更新 egaproject.toml 时应保留原有注释")
	}
}

func TestSyncBlocksDirtyManagedUnlessForced(t *testing.T) {
	project, _ := newSyncFixture(t, config.ProjectTypeRobot, nil)
	writeTestFile(t, project, "_egadapter/core.hpp", "// local dirty change\n")

	cmd := NewSyncCommand(&utils.Options{Root: project})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"--yes"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "_egadapter/core.hpp") {
		t.Fatalf("受管文件脏改动应中止同步并列出路径，实际: %v", err)
	}

	// 加 --force 允许覆盖。
	forced := NewSyncCommand(&utils.Options{Root: project})
	forced.SetArgs([]string{"--yes", "--force"})
	if err := forced.Execute(); err != nil {
		t.Fatalf("--force 应覆盖受管文件，实际失败: %v", err)
	}
	if got := readTestFile(t, project, "_egadapter/core.hpp"); got != "// v0.2.0\n" {
		t.Fatalf("--force 后受管文件未覆盖: %q", got)
	}
}

func TestSyncRejectsForgeTemplateRepo(t *testing.T) {
	project, _ := newSyncFixture(t, config.ProjectTypeForge, nil)
	cmd := NewSyncCommand(&utils.Options{Root: project})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"--yes"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "forge") {
		t.Fatalf("type=forge 仓库应拒绝执行 ega sync，实际: %v", err)
	}
}

func TestCheckForUpdateUsesManifestVersionAndCaches(t *testing.T) {
	project, _ := newSyncFixture(t, config.ProjectTypeRobot, nil)
	home := t.TempDir()
	manifest, err := config.LoadManifest(project)
	if err != nil {
		t.Fatal(err)
	}
	upstream := manifest.UpstreamURL()

	// 首次后台刷新：从真实本地 git fixture 探测最新 tag 并写入统一缓存。
	update.Check(update.Request{
		HomeDir:       home,
		ForgeUpstream: upstream,
		ForgeRoot:     project,
		ResolveForge:  update.LatestStableTag,
	})

	var stderr bytes.Buffer
	spawned := false
	NotifyAndRefreshUpdates(UpdateCheckOptions{
		CLIVersion:  "0.6.1-dev",
		ProjectRoot: project,
		HomeDir:     home,
		Stderr:      &stderr,
		Spawn: func(_ []string) error {
			spawned = true
			return nil
		},
	})
	if spawned {
		t.Fatal("24 小时有效缓存内不应再次触发后台检查")
	}
	msg := stderr.String()
	if !strings.Contains(msg, "EGA-Forge 有新版本 v0.2.0") || !strings.Contains(msg, "当前 0.1.0") || !strings.Contains(msg, "ega sync") {
		t.Fatalf("应在 stderr 提示新版本与当前 manifest 版本，实际 %q", msg)
	}

	cacheFile, err := update.CacheFile(home)
	if err != nil {
		t.Fatal(err)
	}
	state := update.Read(cacheFile)
	entry := state.Forge[upstream]
	if entry.Latest != "v0.2.0" || entry.CheckedAt <= 0 || entry.Failed {
		t.Fatalf("缓存内容不对: %+v", entry)
	}
}

func TestLatestStableTagHonorsTimeout(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("垫片按 Windows 的 cmd 写法准备")
	}
	shim := t.TempDir()
	script := "@echo off\r\nping -n 4 127.0.0.1 >nul\r\n"
	if err := os.WriteFile(filepath.Join(shim, "git.cmd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	start := time.Now()
	_, err := update.LatestStableTag(os.TempDir(), "https://example.invalid/repo.git", 400*time.Millisecond)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("超时的 git 调用应当返回错误")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("超时 400ms 的检查却耗时 %v，子进程拖住了返回", elapsed)
	}
}

func TestSyncRuleGlobMatching(t *testing.T) {
	rules, err := compileSyncRules([]string{
		"_egadapter/",
		"CMakeLists.txt",
		"config/*.schema.yaml",
		"scripts/**/*.sh",
	})
	if err != nil {
		t.Fatalf("compileSyncRules 失败: %v", err)
	}

	shouldMatch := []string{
		"_egadapter/core.hpp",
		"_egadapter/bsp/led.cpp",
		"CMakeLists.txt",
		"config/project.schema.yaml",
		"scripts/release.sh",
		"scripts/ci/check.sh",
	}
	for _, p := range shouldMatch {
		if !matchesSyncRules(p, rules) {
			t.Errorf("期望规则命中 %q，但未命中", p)
		}
	}

	shouldNotMatch := []string{
		"app/CMakeLists.txt",         // 锚定根目录，不误伤子目录同名文件
		"config/targets/robot.yaml",  // 不匹配 *.schema.yaml
		"config/sub/foo.schema.yaml", // 单层 * 不跨目录
		"scripts/release.ps1",        // 扩展名不匹配
		"app/main.cpp",
	}
	for _, p := range shouldNotMatch {
		if matchesSyncRules(p, rules) {
			t.Errorf("期望规则不命中 %q，但命中了", p)
		}
	}
}

func TestSyncFromOutsideCwdWithRootFlag(t *testing.T) {
	project, _ := newSyncFixture(t, config.ProjectTypeRobot, []string{"_egadapter/*.hpp"})
	// 覆盖 exclude 规则仅豁免 custom.hpp，测试通配 exclude 与跨目录 --root。
	writeTestFile(t, project, "egaproject.toml", strings.Replace(
		readTestFile(t, project, "egaproject.toml"),
		`exclude = ["_egadapter/*.hpp"]`,
		`exclude = ["_egadapter/custom.*"]`,
		1,
	))
	gitIn(t, project, "add", "egaproject.toml")
	gitIn(t, project, "commit", "--quiet", "-m", "update exclude")

	// 在完全无关的外部目录放同名文件，并把当前工作目录切过去。
	outside := t.TempDir()
	writeTestFile(t, outside, "CMakeLists.txt", "# outside must stay untouched\n")
	writeTestFile(t, outside, "_egadapter/core.hpp", "// outside core\n")
	writeTestFile(t, outside, "_egadapter/legacy.hpp", "// outside legacy must not be deleted\n")
	t.Chdir(outside)

	cmd := NewSyncCommand(&utils.Options{Root: project})
	cmd.SetArgs([]string{"--yes"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("从外部目录通过 --root 执行 sync 失败: %v", err)
	}

	// 项目内正确同步，且通配 exclude 生效。
	if got := readTestFile(t, project, "_egadapter/core.hpp"); got != "// v0.2.0\n" {
		t.Fatalf("project core.hpp 未更新: %q", got)
	}
	if got := readTestFile(t, project, "_egadapter/custom.hpp"); got != "// robot custom override\n" {
		t.Fatalf("通配 exclude 未生效: %q", got)
	}
	// 外部工作目录的同名文件必须毫发无损。
	if got := readTestFile(t, outside, "CMakeLists.txt"); got != "# outside must stay untouched\n" {
		t.Fatalf("外部目录 CMakeLists.txt 被误改: %q", got)
	}
	if got := readTestFile(t, outside, "_egadapter/legacy.hpp"); got != "// outside legacy must not be deleted\n" {
		t.Fatalf("外部目录 legacy.hpp 被误删或修改: %q", got)
	}
}

func TestSafeJoinWithinRootRejectsEscape(t *testing.T) {
	root := t.TempDir()
	for _, bad := range []string{"../outside.txt", "a/../../outside.txt", ".git/config", ".git", "/etc/passwd", ""} {
		if _, err := safeJoinWithinRoot(root, bad); err == nil {
			t.Errorf("safeJoinWithinRoot(%q) 应当拒绝，却放行了", bad)
		}
	}
	got, err := safeJoinWithinRoot(root, "_egadapter/bsp/led.cpp")
	if err != nil {
		t.Fatalf("合法路径被误拒: %v", err)
	}
	want := filepath.Join(root, "_egadapter", "bsp", "led.cpp")
	if got != want {
		t.Fatalf("safeJoinWithinRoot = %q，期望 %q", got, want)
	}
}

func TestCopySyncFileSkipsUnchangedContent(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "dst.txt")
	if err := os.WriteFile(src, []byte("same content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("same content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(dst, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	changed, err := copySyncFile(src, dst, 0o644)
	if err != nil {
		t.Fatalf("copySyncFile 失败: %v", err)
	}
	if changed {
		t.Fatal("内容一致时应跳过写入并返回 changed=false")
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(oldTime) {
		t.Fatalf("内容一致时不应刷新 mtime: got=%v want=%v", info.ModTime(), oldTime)
	}

	// 上游内容变更时必须真正覆写并返回 changed=true。
	if err := os.WriteFile(src, []byte("updated content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err = copySyncFile(src, dst, 0o644)
	if err != nil {
		t.Fatalf("copySyncFile 更新失败: %v", err)
	}
	if !changed {
		t.Fatal("内容变更时应返回 changed=true")
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "updated content\n" {
		t.Fatalf("更新后内容 = %q", string(got))
	}
}

func TestSyncUpdatesMinCLIAndManagedFromUpstream(t *testing.T) {
	project, upstream := newSyncFixture(t, config.ProjectTypeRobot, nil)

	// 在上游 v0.3.0 中新增受管目录 _hal/、抬高 min_cli 到 0.5.0，并写好上游 egaproject.toml。
	writeSyncTestFile(t, upstream, "_hal/driver.hpp", "// hal v0.3.0\n")
	writeSyncTestFile(t, upstream, config.ManifestFileName, `manifest_version = 1
[project]
name = "EGA-Forge"
type = "forge"
[forge]
version = "0.3.0"
min_cli = "0.5.0"
[sync]
managed = ["_egadapter/", "_hal/", "CMakeLists.txt"]
[targets]
default = "robot"
[targets.robot]
config = "config/targets/robot.yaml"
generated_dir = "app/generated/"
preset = "arm-release"
`)
	runMigrateTestGit(t, upstream, "add", ".")
	runMigrateTestGit(t, upstream, "commit", "-m", "v0.3.0 add _hal and bump min_cli")
	runMigrateTestGit(t, upstream, "tag", "v0.3.0")

	manifest, err := config.LoadManifest(project)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 若当前 CLI 低于上游 min_cli，应先拒绝并提示 ega update。
	if err := syncProject(manifest, syncOptions{Yes: true, CLIVersion: "0.4.0"}); err == nil || !strings.Contains(err.Error(), "ega update") {
		t.Fatalf("CLI 版本低于上游 min_cli 时应拦截，实际：%v", err)
	}

	// 2. CLI 满足要求时，--yes 应同步新增的 _hal/ 并原地更新 version、min_cli 和 managed。
	if err := syncProject(manifest, syncOptions{Yes: true, CLIVersion: "0.6.2"}); err != nil {
		t.Fatalf("syncProject 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, "_hal", "driver.hpp")); err != nil {
		t.Fatalf("新增受管目录 _hal/ 未同步到本地: %v", err)
	}
	updated, err := config.LoadManifest(project)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Forge.Version != "0.3.0" || updated.Forge.MinCLI != "0.5.0" {
		t.Fatalf("清单版本或 min_cli 未更新: %+v", updated.Forge)
	}
	foundHal := false
	for _, m := range updated.Sync.Managed {
		if m == "_hal/" {
			foundHal = true
		}
	}
	if !foundHal {
		t.Fatalf("清单 [sync].managed 缺少 _hal/: %v", updated.Sync.Managed)
	}

	// 3. 若上游 v0.4.0 升到 manifest_version = 2，ega sync 必须拒绝并引导 ega migrate。
	writeSyncTestFile(t, upstream, config.ManifestFileName, "manifest_version = 2\n")
	runMigrateTestGit(t, upstream, "add", config.ManifestFileName)
	runMigrateTestGit(t, upstream, "commit", "-m", "v0.4.0 manifest v2")
	runMigrateTestGit(t, upstream, "tag", "v0.4.0")

	if err := syncProject(updated, syncOptions{Yes: true, Force: true, CLIVersion: "0.6.2"}); err == nil || !strings.Contains(err.Error(), "ega migrate") {
		t.Fatalf("上游 manifest_version 升级时应拒绝 sync 并引导 ega migrate，实际：%v", err)
	}
}

func writeSyncTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

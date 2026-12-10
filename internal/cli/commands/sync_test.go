package commands

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"egaforge/studio/internal/cli/utils"
)

func initUpdateRepoTools(t *testing.T) {
	t.Helper()
	config := filepath.Join(t.TempDir(), "gitconfig")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_AUTHOR_NAME", "EGA Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "EGA Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

// gitIn 在 directory 下执行 git 并返回标准输出；失败直接终止测试。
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

func writeRepoToolsFile(t *testing.T, directory, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readRepoToolsFile(t *testing.T, directory, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(directory, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// newUpdateFixture 造一对仓库：upstream 打 v0.1.0，project 是它的克隆。
// stubCLIInstall 让更新流程的收尾不做网络请求。
func stubCLIInstall(t *testing.T) {
	t.Helper()
	previous := installCLIAfterUpdate
	installCLIAfterUpdate = func(string, string) {}
	t.Cleanup(func() { installCLIAfterUpdate = previous })
}

func newUpdateFixture(t *testing.T) (project, upstream string) {
	t.Helper()
	stubCLIInstall(t)
	initUpdateRepoTools(t)
	base := t.TempDir()
	upstream = filepath.Join(base, "upstream")
	if err := os.MkdirAll(upstream, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, upstream, "init", "--quiet")
	writeRepoToolsFile(t, upstream, "a.txt", "base\n")
	gitIn(t, upstream, "add", ".")
	gitIn(t, upstream, "commit", "--quiet", "-m", "base")
	gitIn(t, upstream, "tag", "v0.1.0")

	project = filepath.Join(base, "project")
	gitIn(t, base, "clone", "--quiet", upstream, project)
	return project, upstream
}

// publishUpdate 在 upstream 上提交一次修改并打标签。
func publishUpdate(t *testing.T, upstream, content, tag string) {
	t.Helper()
	writeRepoToolsFile(t, upstream, "a.txt", content)
	gitIn(t, upstream, "commit", "--quiet", "-am", "更新 "+tag)
	gitIn(t, upstream, "tag", tag)
}

func backupRefs(t *testing.T, project string) string {
	t.Helper()
	return gitIn(t, project, "for-each-ref", "--format=%(refname)", "refs/ega/update-backups")
}

func updateStateExists(t *testing.T, project string) bool {
	t.Helper()
	state, err := updateStatePath(project)
	if err != nil {
		t.Fatal(err)
	}
	_, statErr := os.Stat(state)
	return statErr == nil
}

func TestParseVersionTag(t *testing.T) {
	cases := []struct {
		value string
		ok    bool
		major int
		minor int
		patch int
	}{
		{"v0.2.0", true, 0, 2, 0},
		{"1.10.3", true, 1, 10, 3},
		{"v0.2", false, 0, 0, 0},
		{"0.2.0-dev", false, 0, 0, 0},
		{"release", false, 0, 0, 0},
	}
	for _, testCase := range cases {
		tag, ok := parseVersionTag(testCase.value)
		if ok != testCase.ok {
			t.Fatalf("%s: ok = %v, 期望 %v", testCase.value, ok, testCase.ok)
		}
		if !ok {
			continue
		}
		if tag.major != testCase.major || tag.minor != testCase.minor || tag.patch != testCase.patch {
			t.Fatalf("%s: 解析成 %d.%d.%d", testCase.value, tag.major, tag.minor, tag.patch)
		}
	}
	if compareVersionTags(versionTag{major: 0, minor: 10, patch: 0}, versionTag{major: 0, minor: 9, patch: 9}) <= 0 {
		t.Fatal("0.10.0 应大于 0.9.9")
	}
}

func TestSyncCommandMergesRequestedVersion(t *testing.T) {
	project, upstream := newUpdateFixture(t)
	publishUpdate(t, upstream, "v0.2.0\n", "v0.2.0")
	publishUpdate(t, upstream, "v0.3.0\n", "v0.3.0")

	command := NewSyncCommand(&utils.Options{Root: project}, "0.1.0")
	command.SetArgs([]string{"v0.2.0", "--yes"})
	if err := command.Execute(); err != nil {
		t.Fatalf("sync: %v", err)
	}
	if content := readRepoToolsFile(t, project, "a.txt"); content != "v0.2.0\n" {
		t.Fatalf("sync 应合并指定版本，实际内容 %q", content)
	}
}

func TestSyncCommandRejectsConflictingOptions(t *testing.T) {
	command := NewSyncCommand(&utils.Options{}, "0.1.0")
	command.SilenceUsage = true
	command.SilenceErrors = true
	command.SetArgs([]string{"--continue", "--abort"})
	if err := command.Execute(); err == nil || !strings.Contains(err.Error(), "--continue 和 --abort") {
		t.Fatalf("期望互斥参数错误，实际 %v", err)
	}
}

func TestUpdateProjectFastForwards(t *testing.T) {
	project, upstream := newUpdateFixture(t)
	publishUpdate(t, upstream, "v0.2.0\n", "v0.2.0")

	if err := updateProject(project, "0.1.0", true, ""); err != nil {
		t.Fatalf("updateProject: %v", err)
	}
	if content := readRepoToolsFile(t, project, "a.txt"); content != "v0.2.0\n" {
		t.Fatalf("a.txt = %q，期望合并后的内容", content)
	}
	if refs := backupRefs(t, project); !strings.Contains(refs, "refs/ega/update-backups/") {
		t.Fatalf("缺少 backup ref，实际 %q", refs)
	}
	if updateStateExists(t, project) {
		t.Fatal("更新成功后应删除状态文件")
	}
	if pending, err := hasPendingMerge(project); err != nil || pending {
		t.Fatalf("合并完成后不应残留 MERGE_HEAD（pending=%v, err=%v）", pending, err)
	}
}

func TestUpdateProjectRejectsDirtyWorktree(t *testing.T) {
	project, upstream := newUpdateFixture(t)
	publishUpdate(t, upstream, "v0.2.0\n", "v0.2.0")
	writeRepoToolsFile(t, project, "a.txt", "本地修改\n")

	err := updateProject(project, "0.1.0", true, "")
	if err == nil || !strings.Contains(err.Error(), "工作区有未提交的修改") {
		t.Fatalf("期望脏工作区错误，实际 %v", err)
	}
}

// prepareConflict 制造一次真实冲突：本地改了 a.txt，upstream 也改了同一行。
func prepareConflict(t *testing.T) (project, upstream string) {
	t.Helper()
	project, upstream = newUpdateFixture(t)
	writeRepoToolsFile(t, project, "a.txt", "local\n")
	gitIn(t, project, "commit", "--quiet", "-am", "本地修改")
	publishUpdate(t, upstream, "remote\n", "v0.2.0")
	err := updateProject(project, "0.1.0", true, "")
	if err == nil || !strings.Contains(err.Error(), "更新尚未完成") {
		t.Fatalf("期望冲突错误，实际 %v", err)
	}
	return project, upstream
}

func TestUpdateProjectConflictReportsContinueAndAbort(t *testing.T) {
	project, _ := prepareConflict(t)
	if pending, err := hasPendingMerge(project); err != nil || !pending {
		t.Fatalf("冲突后应有 MERGE_HEAD（pending=%v, err=%v）", pending, err)
	}
	if !updateStateExists(t, project) {
		t.Fatal("冲突后应保留状态文件，供 --continue 复用")
	}
	if err := continueUpdate(project); err == nil || !strings.Contains(err.Error(), "仍有未解决的冲突文件") || !strings.Contains(err.Error(), "ega sync --continue") {
		t.Fatalf("期望未解决冲突提示，实际 %v", err)
	}
}

func TestContinueUpdateCompletesMerge(t *testing.T) {
	project, _ := prepareConflict(t)
	writeRepoToolsFile(t, project, "a.txt", "merged\n")
	gitIn(t, project, "add", "a.txt")

	if err := continueUpdate(project); err != nil {
		t.Fatalf("continueUpdate: %v", err)
	}
	if pending, err := hasPendingMerge(project); err != nil || pending {
		t.Fatalf("合并完成后不应残留 MERGE_HEAD（pending=%v, err=%v）", pending, err)
	}
	if updateStateExists(t, project) {
		t.Fatal("完成后应删除状态文件")
	}
	if content := readRepoToolsFile(t, project, "a.txt"); content != "merged\n" {
		t.Fatalf("a.txt = %q", content)
	}
}

func TestAbortUpdateRestoresHead(t *testing.T) {
	project, _ := prepareConflict(t)
	before := gitIn(t, project, "rev-parse", "HEAD")

	if err := abortUpdate(project); err != nil {
		t.Fatalf("abortUpdate: %v", err)
	}
	if pending, err := hasPendingMerge(project); err != nil || pending {
		t.Fatalf("中止后不应残留 MERGE_HEAD（pending=%v, err=%v）", pending, err)
	}
	if updateStateExists(t, project) {
		t.Fatal("中止后应删除状态文件")
	}
	if content := readRepoToolsFile(t, project, "a.txt"); content != "local\n" {
		t.Fatalf("中止后应恢复本地修改，实际 %q", content)
	}
	if after := gitIn(t, project, "rev-parse", "HEAD"); after != before {
		t.Fatalf("中止后 HEAD 应保持不变：%s → %s", before, after)
	}
}

func TestUpdateCheckWritesCacheOncePerInterval(t *testing.T) {
	project, upstream := newUpdateFixture(t)
	publishUpdate(t, upstream, "v0.2.0\n", "v0.2.0")

	needed, file, err := shouldCheckForUpdate(project)
	if err != nil {
		t.Fatal(err)
	}
	if !needed {
		t.Fatal("首次应执行检查")
	}

	original := os.Stderr
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = writer
	CheckForUpdate(project, "0.1.0")
	_ = writer.Close()
	os.Stderr = original
	message, _ := io.ReadAll(reader)
	_ = reader.Close()
	if !strings.Contains(string(message), "有新版本 v0.2.0") || !strings.Contains(string(message), "ega sync") {
		t.Fatalf("应在 stderr 提示新版本及 sync 命令，实际 %q", string(message))
	}

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("检查后应写入缓存 %s: %v", file, err)
	}
	var cache updateCheckCache
	if err := json.Unmarshal(data, &cache); err != nil {
		t.Fatalf("缓存不是合法 JSON: %v", err)
	}
	if cache.Latest != "v0.2.0" || cache.CheckedAt <= 0 {
		t.Fatalf("缓存内容不对: %+v", cache)
	}

	needed, _, err = shouldCheckForUpdate(project)
	if err != nil {
		t.Fatal(err)
	}
	if needed {
		t.Fatal("24 小时内不应重复检查")
	}
}

// TestLatestStableTagHonorsTimeout 守住顺带检查的超时线：git 无响应时必须在
// 传入的时限内返回，否则每条命令退出前都要卡整段网络等待。
func TestLatestStableTagHonorsTimeout(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("垫片按 Windows 的 cmd 写法准备")
	}
	project := t.TempDir()
	shim := t.TempDir()
	// 用 ping 冒充会派生子进程的 git：git 被杀掉后 ping 仍握着管道不放，
	// 只有 WaitDelay 能让 Run 及时返回（否则会一直等到 ping 结束）。
	// 取 4 次回显约 3 秒，测试收尾时它已经退出，临时目录还能正常删除。
	if err := os.WriteFile(filepath.Join(shim, "git.cmd"),
		[]byte("@echo off\r\nping -n 4 127.0.0.1 >nul\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	started := time.Now()
	if _, err := latestStableTagWithin(project, "origin", 500*time.Millisecond); err == nil {
		t.Fatal("无响应的 git 应当超时失败")
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("超时没有生效，耗时 %v（应当只等 ctx 时限加 WaitDelay）", elapsed)
	}
	time.Sleep(3 * time.Second)
}

func TestUpdateCheckFailureRetriesAfterShortInterval(t *testing.T) {
	project, _ := newUpdateFixture(t)
	file, err := gitPath(project, "ega/update-check.json")
	if err != nil {
		t.Fatal(err)
	}

	writeUpdateCheckCache(file, updateCheckCache{CheckedAt: time.Now().UnixMilli(), Failed: true})
	needed, _, err := shouldCheckForUpdate(project)
	if err != nil {
		t.Fatal(err)
	}
	if needed {
		t.Fatal("刚失败过不应立刻重试")
	}

	stale := time.Now().Add(-updateCheckFailureInterval - time.Minute).UnixMilli()
	writeUpdateCheckCache(file, updateCheckCache{CheckedAt: stale, Failed: true})
	needed, _, err = shouldCheckForUpdate(project)
	if err != nil {
		t.Fatal(err)
	}
	if !needed {
		t.Fatal("超过失败重试间隔后应重新检查")
	}
}

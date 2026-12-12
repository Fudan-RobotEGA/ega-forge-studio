package commands

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
)

func writeMigrateTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runMigrateTestGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	res, err := gitCapture(dir, updateGitTimeout, nil, args...)
	if err != nil || res.code != 0 {
		t.Fatalf("git %v 失败: err=%v code=%d stderr=%s", args, err, res.code, res.stderr)
	}
}

func newMigrateCLIUpstream(t *testing.T) string {
	t.Helper()
	upstream := t.TempDir()
	writeMigrateTestFile(t, upstream, config.ManifestFileName, `manifest_version = 1
[project]
name = "EGA-Forge"
type = "forge"
mcu = "stm32h723vgt6"
[forge]
version = "0.5.0"
min_cli = "0.4.0"
[sync]
managed = [
    "_bench/",
    "_cmake/",
    "_egadapter/",
    "_third_party/",
    "CMakeLists.txt",
    "CMakePresets.json",
    "config/project.schema.yaml",
]
[targets]
default = "robot"
[targets.robot]
variant = "competition"
config = "config/targets/robot.yaml"
generated_dir = "app/generated/"
preset = "arm-release"
debug_preset = "arm-debug"
`)
	writeMigrateTestFile(t, upstream, "CMakeLists.txt", "# new 0.5.0\n")
	writeMigrateTestFile(t, upstream, "CMakePresets.json", `{"version":6,"configurePresets":[{"name":"arm-release"},{"name":"arm-debug"}],"buildPresets":[{"name":"arm-release","configurePreset":"arm-release"},{"name":"arm-debug","configurePreset":"arm-debug"}]}`)
	writeMigrateTestFile(t, upstream, "_egadapter/bsp/dwt.hpp", "#pragma once\n")
	writeMigrateTestFile(t, upstream, "_cmake/arm.cmake", "# cmake\n")
	writeMigrateTestFile(t, upstream, "_third_party/hal.c", "// hal\n")
	writeMigrateTestFile(t, upstream, "_bench/main.cpp", "int main(){return 0;}\n")
	writeMigrateTestFile(t, upstream, "config/project.schema.yaml", "schema: 1\n")

	runMigrateTestGit(t, upstream, "init", "--quiet")
	initSyncTestGitEnv(t)
	runMigrateTestGit(t, upstream, "add", ".")
	runMigrateTestGit(t, upstream, "commit", "-m", "v0.5.0")
	runMigrateTestGit(t, upstream, "tag", "v0.5.0")
	return upstream
}

func newMigrateCLILegacyRepo(t *testing.T) string {
	t.Helper()
	project := t.TempDir()
	writeMigrateTestFile(t, project, "VERSION", "0.4.2\n")
	writeMigrateTestFile(t, project, "CMakeLists.txt", "# old 0.4.2\n")
	writeMigrateTestFile(t, project, "_ega/bsp/dwt.hpp", "#pragma once\n")
	writeMigrateTestFile(t, project, "_cmake/arm.cmake", "# old\n")
	writeMigrateTestFile(t, project, "_third_party/hal.c", "// old\n")
	writeMigrateTestFile(t, project, "config/schema/project.schema.yaml", "old: 1\n")
	writeMigrateTestFile(t, project, "config/targets/robot.yaml", "schema_version: 1\ndevices: {}\n")
	writeMigrateTestFile(t, project, "app/main_user.cpp", "#include \"_ega/bsp/dwt.hpp\"\n")

	runMigrateTestGit(t, project, "init", "--quiet")
	initSyncTestGitEnv(t)
	runMigrateTestGit(t, project, "add", ".")
	runMigrateTestGit(t, project, "commit", "-m", "init legacy")
	return project
}

func TestRunMigrateDryRunDirtyGuardAndApply(t *testing.T) {
	upstream := newMigrateCLIUpstream(t)
	project := newMigrateCLILegacyRepo(t)
	settings := &utils.Options{Root: project, CLIVersion: "0.6.2"}

	// 1. --dry-run 只预览不改文件
	var dryOut bytes.Buffer
	if err := runMigrate(&dryOut, settings, migrateCommandOptions{
		DryRun:      true,
		UpstreamURL: upstream,
	}); err != nil {
		t.Fatalf("--dry-run 失败: %v", err)
	}
	if !strings.Contains(dryOut.String(), "EGA Migrate 迁移计划") || !strings.Contains(dryOut.String(), "app/main_user.cpp:1") {
		t.Fatalf("--dry-run 输出缺少关键预览信息：\n%s", dryOut.String())
	}
	if _, err := os.Stat(config.ManifestPath(project)); !os.IsNotExist(err) {
		t.Fatal("--dry-run 不应写入 egaproject.toml")
	}

	// 2. 工作区脏改动时默认拒绝迁移
	writeMigrateTestFile(t, project, "app/dirty.txt", "uncommitted")
	if err := runMigrate(&bytes.Buffer{}, settings, migrateCommandOptions{
		Yes:         true,
		UpstreamURL: upstream,
	}); err == nil || !strings.Contains(err.Error(), "未提交修改") {
		t.Fatalf("脏工作区应中止迁移，实际：%v", err)
	}
	_ = os.Remove(filepath.Join(project, "app", "dirty.txt"))

	// 3. 正式迁移 + 自动创建回滚标签 + doctor 验证
	var out bytes.Buffer
	if err := runMigrate(&out, settings, migrateCommandOptions{
		Yes:         true,
		UpstreamURL: upstream,
	}); err != nil {
		t.Fatalf("正式迁移失败: %v\n%s", err, out.String())
	}
	text := out.String()
	if !strings.Contains(text, "已创建本地回滚标签：pre-migrate-") || !strings.Contains(text, "EGA Doctor") || !strings.Contains(text, "0 个错误") {
		t.Fatalf("迁移输出缺少回滚标签或 doctor 0 错误验证：\n%s", text)
	}
	// 4. 迁移后再次执行 migrate 应提示已存在 egaproject.toml
	if err := runMigrate(&bytes.Buffer{}, settings, migrateCommandOptions{
		DryRun:      true,
		UpstreamURL: upstream,
	}); err == nil || !strings.Contains(err.Error(), "ega sync") {
		t.Fatalf("已迁移工程应引导改用 ega sync，实际：%v", err)
	}
}

package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/cli/utils"
)

func TestResolveExperimentDir(t *testing.T) {
	workspace := t.TempDir()
	project := filepath.Join(workspace, "forge")
	if err := os.MkdirAll(filepath.Join(project, "config", "targets"), 0o755); err != nil {
		t.Fatal(err)
	}
	const manifest = `manifest_version = 1

[project]
name = "FakeForge"
type = "robot"

[forge]
version = "0.5.0"
min_cli = "0.4.0"

[targets]
default = "robot"

[targets.robot]
variant = "competition"
config = "config/targets/robot.yaml"
generated_dir = "app/generated/"
preset = "arm-release"
`
	if err := os.WriteFile(filepath.Join(project, "egaproject.toml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	runPath := filepath.Join(project, runsDirName, "imu-01", "20260401T120000Z")
	if err := os.MkdirAll(runPath, 0o755); err != nil {
		t.Fatal(err)
	}
	standalone := filepath.Join(workspace, "standalone-run")
	if err := os.MkdirAll(standalone, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)
	t.Setenv("EGA_ROOT", "")

	// 通过相对路径 --root 解析运行名。
	got, err := resolveExperimentDir(&utils.Options{Root: "forge"}, filepath.Join("imu-01", "20260401T120000Z"))
	if err != nil {
		t.Fatalf("按 --root 解析运行名失败: %v", err)
	}
	if got != runPath {
		t.Fatalf("resolveExperimentDir = %q，期望 %q", got, runPath)
	}

	// 不在项目目录内时，直接传入本地实验目录也能工作。
	got, err = resolveExperimentDir(&utils.Options{}, "standalone-run")
	if err != nil {
		t.Fatalf("独立目录解析失败: %v", err)
	}
	if got != standalone {
		t.Fatalf("resolveExperimentDir(standalone) = %q，期望 %q", got, standalone)
	}

	// 显式指定了无效 --root 且参数不是本地目录时，应返回 --root 校验错误。
	_, err = resolveExperimentDir(&utils.Options{Root: filepath.Join(workspace, "missing")}, "nonexistent-run")
	if err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("期望透出 --root 错误，实际: %v", err)
	}
}

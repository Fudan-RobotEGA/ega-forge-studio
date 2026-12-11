package commands

import (
	"os"
	"path/filepath"
	"testing"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
)

func TestConfigGenerateAndCheckPerTarget(t *testing.T) {
	root := t.TempDir()
	const manifest = `manifest_version = 1

[project]
name = "CheckDemo"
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

[targets.bench]
variant = "bench"
config = "config/targets/bench.yaml"
generated_dir = "bench/generated/"
preset = "arm-bench"
`
	if err := os.WriteFile(filepath.Join(root, config.ManifestFileName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	targetsDir := filepath.Join(root, "config", "targets")
	if err := os.MkdirAll(targetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	minimal := "schema_version: 1\ndevices: {}\n"
	if err := os.WriteFile(filepath.Join(targetsDir, "robot.yaml"), []byte(minimal), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetsDir, "bench.yaml"), []byte(minimal), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app", "main.cpp.template"), []byte("int main() { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) error {
		cmd := NewConfigCommand(&utils.Options{Root: root, Format: "human"})
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		cmd.SetArgs(args)
		return cmd.Execute()
	}

	// 不传 target 时按 [targets].default（robot）生成与检查。
	if err := run("generate"); err != nil {
		t.Fatalf("生成默认目标失败: %v", err)
	}
	if err := run("generate", "--check"); err != nil {
		t.Fatalf("检查默认目标失败: %v", err)
	}

	// bench 尚未生成时，检查 bench 应严格报错。
	if err := run("generate", "--check", "bench"); err == nil {
		t.Fatal("bench 尚未生成时 --check bench 应报错")
	}

	// 生成 bench 后检查通过；篡改文件后检查报错。
	if err := run("generate", "bench"); err != nil {
		t.Fatalf("生成 bench 失败: %v", err)
	}
	if err := run("generate", "--check", "bench"); err != nil {
		t.Fatalf("生成后 --check bench 失败: %v", err)
	}
	canHeader := filepath.Join(root, "bench", "generated", "can_config.hpp")
	if err := os.WriteFile(canHeader, []byte("// drifted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run("generate", "--check", "bench"); err == nil {
		t.Fatal("bench/generated/ 内容漂移时 --check bench 应报错")
	}
}

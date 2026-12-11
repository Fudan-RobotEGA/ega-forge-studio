package commands

import (
	"os"
	"path/filepath"
	"testing"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
)

func TestConfigGenerateCheckSkipsMissingBenchOnAll(t *testing.T) {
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
	// 提供 app/main.cpp.template 供 robot 首次生成时 scaffold 使用。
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

	// 仅生成 robot，不生成 bench/generated/。
	if err := run("generate", "robot"); err != nil {
		t.Fatalf("生成 robot 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "bench", "generated")); !os.IsNotExist(err) {
		t.Fatalf("仅生成 robot 时不应创建 bench/generated")
	}

	// --check --all 应跳过尚未生成的 bench 目标并通过。
	if err := run("generate", "--check", "--all"); err != nil {
		t.Fatalf("generate --check --all 应跳过未生成的 bench 目标，实际失败: %v", err)
	}

	// 显式检查 bench 目标时应严格报错。
	if err := run("generate", "--check", "bench"); err == nil {
		t.Fatal("显式 --check bench 在 bench/generated/ 不存在时应报错")
	}

	// 生成 bench 后，显式与 --all 检查均应通过。
	if err := run("generate", "bench"); err != nil {
		t.Fatalf("生成 bench 失败: %v", err)
	}
	if err := run("generate", "--check", "bench"); err != nil {
		t.Fatalf("生成后 --check bench 失败: %v", err)
	}
	if err := run("generate", "--check", "--all"); err != nil {
		t.Fatalf("生成后 --check --all 失败: %v", err)
	}

	// 篡改已存在的 bench 生成文件后，--check --all 必须报错。
	canHeader := filepath.Join(root, "bench", "generated", "can_config.hpp")
	if err := os.WriteFile(canHeader, []byte("// drifted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run("generate", "--check", "--all"); err == nil {
		t.Fatal("bench/generated/ 存在且内容漂移时，--check --all 应报错")
	}
}

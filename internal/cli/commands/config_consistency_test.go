package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
)

func generationFixture(t *testing.T, output, variant string) (string, func(...string) error) {
	t.Helper()
	root := t.TempDir()
	manifest := `manifest_version = 1
[project]
name = "test"
type = "robot"
[forge]
version = "0.5.0"
min_cli = "0.1.0"
[targets]
default = "demo"
[targets.demo]
variant = "` + variant + `"
config = "demo.yaml"
generated_dir = "` + output + `"
preset = "release"
[targets.other]
config = "other/settings.conf"
generated_dir = "out/other"
preset = "other"
`
	for path, source := range map[string]string{
		config.ManifestFileName: manifest,
		"demo.yaml":             "schema_version: 1\nfsm: [drive]\n",
		"config/fsm/drive.md":   "```mermaid\nstateDiagram-v2\n    [*] --> idle\n    idle --> run\n```\n",
		"other/settings.conf":   "schema_version: 1\n",
	} {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, func(args ...string) error {
		cmd := NewConfigCommand(&utils.Options{Root: root, Format: "human"})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(args)
		return cmd.Execute()
	}
}

func TestGenerateProtectsProjectFilesAndRejectsBenchFSM(t *testing.T) {
	for _, tc := range []struct{ dir, variant, problem string }{
		{"app", "competition", "generated_dir"},
		{"other", "competition", "settings.conf"},
		{"bench/generated", "bench", "仅竞赛目标"},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			root, run := generationFixture(t, tc.dir, tc.variant)
			if err := run("generate"); err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("生成应失败：%v", err)
			}
			if err := run("check"); err == nil {
				t.Fatal("配置检查应失败")
			}
			if _, err := os.Stat(filepath.Join(root, tc.dir, "can_config.hpp")); !os.IsNotExist(err) {
				t.Fatal("拒绝前已写盘")
			}
			if data, err := os.ReadFile(filepath.Join(root, "other/settings.conf")); err != nil || string(data) != "schema_version: 1\n" {
				t.Fatal("其他目标配置受损")
			}
		})
	}
}

func TestGenerateCustomIncludesAndWiring(t *testing.T) {
	root, run := generationFixture(t, "out/alpha", "competition")
	if err := run("generate"); err != nil {
		t.Fatal(err)
	}
	for file, include := range map[string]string{
		"app/robot.hpp":                         `#include "../out/alpha/fsm_robots_generated.hpp"`,
		"app/pipeline/init.cpp":                 `#include "../../out/alpha/robot_startup_generated.hpp"`,
		"out/alpha/robot_startup_generated.hpp": `#include "var_table_generated.hpp"`,
	} {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil || !strings.Contains(string(data), include) {
			t.Fatalf("%s 缺少 %s：%v", file, include, err)
		}
	}
	update := filepath.Join(root, config.FsmUpdateSource)
	data, err := os.ReadFile(update)
	if err != nil {
		t.Fatal(err)
	}
	commented := strings.Replace(string(data), config.FsmStepCall, config.FsmStepCall+" // 每周期一次", 1)
	if err := os.WriteFile(update, []byte(commented), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"generate"}, {"check"}, {"generate", "--check"}} {
		if err := run(args...); err != nil {
			t.Fatalf("%v：%v", args, err)
		}
	}
	if err := os.WriteFile(update, []byte("/*\n"+commented+"\n*/"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run("generate"); err == nil || !strings.Contains(err.Error(), config.FsmStepCall) {
		t.Fatalf("注释中的调用被误判为已接线：%v", err)
	}
}

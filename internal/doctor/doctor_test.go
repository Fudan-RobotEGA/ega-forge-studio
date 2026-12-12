package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/config"
)

const manifest = `manifest_version = 1
[project]
name = "Demo"
type = "robot"
[forge]
version = "0.5.0"
min_cli = "0.4.0"
[targets]
default = "hero"
[targets.hero]
config = "config/targets/hero.yaml"
generated_dir = "app/generated/"
preset = "release"
debug_preset = "debug"
[targets.rig]
variant = "bench"
config = "config/targets/rig.yaml"
generated_dir = "bench/generated/"
preset = "bench"
`

const presets = `{
 "version":6,
 "configurePresets":[
  {"name":"base","hidden":true,"toolchainFile":"${sourceDir}/_cmake/arm.cmake"},
  {"name":"release","inherits":"base"},
  {"name":"debug","inherits":["release","base"]},
  {"name":"bench"}],
 "buildPresets":[
  {"name":"release","configurePreset":"release"},
  {"name":"debug","configurePreset":"debug"},
  {"name":"bench","configurePreset":"bench"}]
}`
const validYAML = "schema_version: 1\ndevices: {}\n"

func put(t *testing.T, root, name, text string) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func project(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, file := range []string{"_cmake/arm.cmake", "_egadapter/entry.cpp", "_third_party/core.c", "_bench/main.cpp", "config/project.schema.yaml", "CMakeLists.txt"} {
		put(t, root, file, "")
	}
	put(t, root, config.ManifestFileName, manifest)
	put(t, root, "CMakePresets.json", presets)
	put(t, root, "config/targets/hero.yaml", validYAML)
	put(t, root, "config/targets/rig.yaml", validYAML)
	return root
}

func expect(t *testing.T, r *Report, id, target string, status Status) {
	t.Helper()
	if r == nil {
		t.Fatalf("未生成报告：%s", id)
	}
	for _, c := range r.Checks {
		if c.ID == id && c.Target == target {
			if c.Status != status {
				t.Fatalf("%s %s 期望 %q，得到 %+v", id, target, status, c)
			}
			return
		}
	}
	if status != "" {
		t.Fatalf("缺少 %s %s：%+v", id, target, r.Checks)
	}
}

func TestDiscoveryAndBrokenManifest(t *testing.T) {
	root := t.TempDir()
	if r := Inspect(Options{Start: root}); r != nil {
		t.Fatalf("普通目录误判为工程：%+v", r)
	}
	expect(t, Inspect(Options{Start: root, Required: true}), "project.not_found", "", Error)
	expect(t, Inspect(Options{Root: root}), "manifest.missing", "", Error)
	expect(t, Inspect(Options{Root: filepath.Join(root, "absent")}), "project.not_found", "", Error)
	for _, file := range []string{"_cmake/toolchain.cmake", "_egadapter/nested/file.hpp", "CMakeLists.txt"} {
		put(t, root, file, "")
	}
	o := Options{Start: filepath.Join(root, "_egadapter/nested")}
	r := Inspect(o)
	expect(t, r, "manifest.missing", "", Error)
	if r.Root != root {
		t.Fatalf("根目录 %q", r.Root)
	}
	put(t, root, config.ManifestFileName, "[broken")
	r = Inspect(o)
	expect(t, r, "manifest.invalid", "", Error)
	expect(t, r, "layout.directory_missing", "", Error)
	expect(t, r, "targets.skipped", "", Skip)
	expect(t, r, "config.skipped", "", Skip)
	if _, err := config.FindProjectRoot(o.Start); err != nil {
		t.Fatal(err)
	}

	legacy := t.TempDir()
	put(t, legacy, "VERSION", "0.4.2\n")
	put(t, legacy, "_ega/bsp/dwt.hpp", "")
	put(t, legacy, "CMakeLists.txt", "")
	put(t, legacy, "config/targets/robot.yaml", validYAML)
	lr := Inspect(Options{Start: filepath.Join(legacy, "_ega")})
	expect(t, lr, "project.legacy", "", Error)
	expect(t, lr, "targets.skipped", "", Skip)
}

func TestTargetSelectionAndIndependentChecks(t *testing.T) {
	root := project(t)
	put(t, root, "config/targets/rig.yaml", "bad: [")
	put(t, root, "config/targets/extra.yml", validYAML)
	put(t, root, "CMakePresets.json", strings.Replace(presets, `"name":"bench"`, `"name":"renamed"`, 1))
	r := Inspect(Options{Root: root, CLIVersion: "0.3.0"})
	expect(t, r, "manifest.cli_too_old", "", Error)
	expect(t, r, "target.preset_invalid", "rig", Error)
	expect(t, r, "target.undeclared", "", Warn)
	expect(t, r, "config.invalid", "rig", "")
	expect(t, r, "config.valid", "hero", OK)
	expect(t, r, "generated.missing", "hero", Warn)
	expect(t, r, "layout.scaffold_missing", "", Warn)
	if _, err := os.Stat(filepath.Join(root, "app")); !os.IsNotExist(err) {
		t.Fatal("诊断创建了应用目录")
	}
	r = Inspect(Options{Root: root, Target: "rig"})
	expect(t, r, "config.invalid", "rig", Error)
	expect(t, r, "config.valid", "hero", "")
	expect(t, r, "code.skipped", "rig", Skip)
	expect(t, Inspect(Options{Root: root, Target: "unknown"}), "target.unknown", "unknown", Error)
	put(t, root, "config/targets/hero.yaml", "schema_version: 1\nunknown: true\n")
	if err := os.Remove(filepath.Join(root, "config/targets/rig.yaml")); err != nil {
		t.Fatal(err)
	}
	r = Inspect(Options{Root: root, AllTargets: true})
	expect(t, r, "config.invalid", "hero", Error)
	expect(t, r, "target.config_missing", "rig", Error)
	expect(t, r, "config.skipped", "rig", Skip)
}

func TestGeneratedAndScaffoldReadOnly(t *testing.T) {
	root := project(t)
	cfg, err := config.Load(root, "hero")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Generate(cfg, true); err != nil {
		t.Fatal(err)
	}
	r := Inspect(Options{Root: root, CLIVersion: "0.6.0"})
	for _, c := range r.Checks {
		if c.Status == Error || c.Status == Warn {
			t.Fatalf("正常工程误报：%+v", c)
		}
	}
	expect(t, r, "generated.valid", "hero", OK)
	put(t, root, "app/generated/can_config.hpp", "changed")
	put(t, root, "app/generated/stale.hpp", "stale")
	if err := os.Remove(filepath.Join(root, "app/generated/device_instances_generated.hpp")); err != nil {
		t.Fatal(err)
	}
	r = Inspect(Options{Root: root, AllTargets: true})
	for _, kind := range []string{"missing", "different", "stale"} {
		expect(t, r, "generated."+kind, "hero", Warn)
	}
	expect(t, r, "fsm.skipped", "rig", Skip)
	expect(t, r, "generated.skipped", "rig", Skip)
	expect(t, r, "generated.missing", "rig", "")
	for file, want := range map[string]string{"can_config.hpp": "changed", "stale.hpp": "stale"} {
		data, err := os.ReadFile(filepath.Join(cfg.GeneratedDir, file))
		if err != nil || string(data) != want {
			t.Fatalf("诊断修改了 %s", file)
		}
	}
}

func TestBenchGenerationIsOptionalUntilFilesExist(t *testing.T) {
	root := project(t)
	cfg, err := config.Load(root, "rig")
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Root: root, Target: "rig", CLIVersion: "0.6.3"}
	for _, emptyDir := range []bool{false, true} {
		if emptyDir {
			if err := os.MkdirAll(cfg.GeneratedDir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		r := Inspect(opts)
		expect(t, r, "generated.skipped", "rig", Skip)
		for _, c := range r.Checks {
			if c.Target == "rig" && (c.Status == Warn || c.Status == Error) {
				t.Fatalf("未生成的 Bench 应按需跳过：%+v", c)
			}
		}
	}
	if _, err := config.Generate(cfg, false); err != nil {
		t.Fatal(err)
	}
	expect(t, Inspect(opts), "generated.valid", "rig", OK)
	if err := os.Remove(filepath.Join(cfg.GeneratedDir, "device_instances_generated.hpp")); err != nil {
		t.Fatal(err)
	}
	r := Inspect(opts)
	expect(t, r, "generated.missing", "rig", Warn)
	expect(t, r, "generated.skipped", "rig", "")
}

func TestOutputSafetyAndIncludes(t *testing.T) {
	root := project(t)
	put(t, root, "app/keep.cpp", "// user")
	put(t, root, "file", "not a directory")
	put(t, root, "_egadapter/entry.cpp", `#include "app/generated/can_config.hpp"`)
	for _, dir := range []string{"app/", "app/tasks/", "config/", "config/targets/", "file", ".git/objects/", "bench/generated/", "app/custom/"} {
		put(t, root, config.ManifestFileName, strings.Replace(manifest, "app/generated/", dir, 1))
		r := Inspect(Options{Root: root})
		expect(t, r, "target.generated_dir_invalid", "hero", Error)
		expect(t, r, "generated.skipped", "hero", Skip)
		expect(t, r, "generated.stale", "hero", "")
	}
	put(t, root, "_egadapter/entry.cpp", `#include "app/custom/can_config.hpp"`)
	expect(t, Inspect(Options{Root: root}), "target.generated_dir_invalid", "hero", "")
	// 生成目录中意外放了 .md 文件时，不应直接报目录非法 Error，而应交给 generated.stale 提示。
	put(t, root, config.ManifestFileName, manifest)
	put(t, root, "app/generated/README.md", "note")
	r := Inspect(Options{Root: root})
	expect(t, r, "target.generated_dir_invalid", "hero", "")
	expect(t, r, "generated.stale", "hero", Warn)
	shared := strings.NewReplacer("config/targets/rig.yaml", "config/targets/hero.yaml", "bench/generated/", "app/generated/", `variant = "bench"`, `variant = "competition"`).Replace(manifest)
	put(t, root, config.ManifestFileName, shared)
	r = Inspect(Options{Root: root})
	expect(t, r, "target.shared_config", "rig", Warn)
	expect(t, r, "target.generated_dir_conflict", "rig", Warn)
}

func TestEscapingSymlink(t *testing.T) {
	root, outside := project(t), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "app")); err != nil {
		t.Skipf("当前环境无法创建目录符号链接：%v", err)
	}
	put(t, root, config.ManifestFileName, manifest+"[sync]\nmanaged = [\"app/**\"]\n")
	r := Inspect(Options{Root: root})
	expect(t, r, "target.generated_dir_invalid", "hero", Error)
	expect(t, r, "generated.skipped", "hero", Skip)
	expect(t, r, "sync.unsafe", "", Error)
}

func TestPresets(t *testing.T) {
	root := project(t)
	for _, tc := range []struct {
		from, to, id string
		status       Status
	}{
		{`"inherits":"base"`, `"inherits":"debug"`, "target.preset_invalid", Error},
		{`"inherits":"base"`, `"inherits":"gone"`, "target.preset_invalid", Error},
		{`"name":"debug","configurePreset":"debug"`, `"name":"other","configurePreset":"debug"`, "target.build_preset_invalid", Error},
		{`"configurePreset":"debug"`, `"configurePreset":"release"`, "target.build_preset_mismatch", Error},
		{`arm.cmake`, `missing.cmake`, "target.toolchain_missing", Error},
		{`"hidden":true`, `"hidden":true,"cacheVariables":{"EGA_CONFIG_TARGET":{"type":"STRING","value":"x"}}`, "target.preset_target", Warn},
		{`"hidden":true`, `"hidden":true,"cacheVariables":{"EGA_FIRMWARE_VARIANT":"bench"}`, "target.preset_variant", Warn},
	} {
		put(t, root, "CMakePresets.json", strings.Replace(presets, tc.from, tc.to, 1))
		expect(t, Inspect(Options{Root: root}), tc.id, "hero", tc.status)
	}
	put(t, root, "CMakePresets.json", "{")
	r := Inspect(Options{Root: root})
	expect(t, r, "layout.presets_invalid", "", Error)
	expect(t, r, "target.preset_skipped", "hero", Skip)
	expect(t, r, "config.valid", "hero", OK)
}

func TestWiringAndOverrides(t *testing.T) {
	root := project(t)
	put(t, root, "config/targets/hero.yaml", validYAML+`fsm: [probe]
overrides:
  rate: {file: core.c, match: 'rate =', base_value: 1, value: 2}
`)
	put(t, root, "config/fsm/probe.md", "```mermaid\nstateDiagram-v2\n    [*] --> idle\n    idle --> run\n```\n")
	put(t, root, "app/robot.hpp", "")
	put(t, root, "app/pipeline/update.cpp", "")
	put(t, root, "core.c", "rate = 1;")
	r := Inspect(Options{Root: root})
	expect(t, r, "robot.safety_missing", "hero", Error)
	expect(t, r, "fsm.wiring_missing", "hero", Error)
	expect(t, r, "fsm.actions_missing", "hero", Warn)
	expect(t, r, "override.pending", "hero", Warn)
	put(t, root, "core.c", "rate = 3;")
	expect(t, Inspect(Options{Root: root}), "override.different", "hero", Warn)
	put(t, root, "core.c", "rate = 2;")
	expect(t, Inspect(Options{Root: root}), "override.applied", "hero", OK)
	put(t, root, "core.c", "no match")
	expect(t, Inspect(Options{Root: root}), "override.invalid", "hero", Error)
}

func TestSyncDiagnostics(t *testing.T) {
	root := project(t)
	put(t, root, config.ManifestFileName, manifest+`[sync]
managed = ["config/", " ./config/ ", "missing/", "bad[", ".git/", "_egadapter/**/*.cpp"]
exclude = ["_egadapter/entry.cpp", "unused/"]
`)
	r := Inspect(Options{Root: root})
	expect(t, r, "sync.invalid", "", Error)
	for _, id := range []string{"duplicate", "managed_missing", "exclude_unmatched", "business"} {
		expect(t, r, "sync."+id, "", Warn)
	}
	for _, c := range r.Checks {
		if c.Path == "_egadapter/entry.cpp" {
			t.Fatalf("误报排除路径：%+v", c)
		}
	}
}

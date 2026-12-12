package migrate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/doctor"
	"egaforge/studio/internal/migrate"
)

func putFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newLegacyProjectFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	putFile(t, root, "VERSION", "0.4.2\n")
	putFile(t, root, "CMakeLists.txt", "# old cmake")
	putFile(t, root, "CMakePresets.json", `{"configurePresets":[{"name":"old"}]}`)
	putFile(t, root, "_ega/bsp/dwt.hpp", "#pragma once\n")
	putFile(t, root, "_cmake/arm.cmake", "# old")
	putFile(t, root, "_third_party/hal.c", "// hal")
	putFile(t, root, "_tools/old.py", "print(1)")
	putFile(t, root, "ega.cmd", "@echo off\r\n")
	putFile(t, root, "AGENT.md", "# old agent")
	putFile(t, root, "config/schema/project.schema.yaml", "old: true\n")
	putFile(t, root, "config/targets/robot.yaml", "schema_version: 1\ndevices: {}\n")
	putFile(t, root, "config/targets/test.yaml", "schema_version: 1\ndevices: {}\n")
	putFile(t, root, "bench/scenarios/dji-01.yaml", "official: true\n")
	putFile(t, root, "bench/scenarios/my_custom.yaml", "custom: true\n")
	putFile(t, root, "app/user.cpp", strings.Join([]string{
		`#include "_ega/bsp/dwt.hpp"`,
		`#include "../_ega/algorithm/pid.hpp"`,
		`// 参考 _ega/bsp/dwt.hpp 的注释不应被替换`,
		`namespace ega::app { int use_ega_mode = 1; const char* note = "_ega/text"; }`,
		"",
	}, "\n"))
	return root
}

func newUpstreamFixture(t *testing.T) string {
	t.Helper()
	up := t.TempDir()
	putFile(t, up, config.ManifestFileName, `manifest_version = 1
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
[targets.bench]
variant = "bench"
config = "config/targets/bench.yaml"
generated_dir = "bench/generated/"
preset = "arm-bench"
`)
	putFile(t, up, "CMakeLists.txt", "# new cmake 0.5.0\n")
	putFile(t, up, "CMakePresets.json", `{
  "version": 6,
  "configurePresets": [
    {"name": "arm-release"},
    {"name": "arm-debug"},
    {"name": "arm-bench"}
  ],
  "buildPresets": [
    {"name": "arm-release", "configurePreset": "arm-release"},
    {"name": "arm-debug", "configurePreset": "arm-debug"},
    {"name": "arm-bench", "configurePreset": "arm-bench"}
  ]
}`)
	putFile(t, up, "_egadapter/bsp/dwt.hpp", "#pragma once // 0.5.0\n")
	putFile(t, up, "_cmake/arm.cmake", "# new cmake\n")
	putFile(t, up, "_third_party/hal.c", "// new hal\n")
	putFile(t, up, "_bench/main.cpp", "int main() { return 0; }\n")
	putFile(t, up, "_bench/scenarios/dji-01.yaml", "official: 0.5.0\n")
	putFile(t, up, "config/project.schema.yaml", "schema: 0.5.0\n")
	return up
}

func TestLegacyDetection(t *testing.T) {
	empty := t.TempDir()
	if migrate.IsLegacyProject(empty) {
		t.Fatal("普通目录不应判为旧工程")
	}
	legacy := newLegacyProjectFixture(t)
	if !migrate.IsLegacyProject(legacy) {
		t.Fatal("应识别旧版工程")
	}
	if ver := migrate.ReadLegacyVersion(legacy); ver != "0.4.2" {
		t.Fatalf("VERSION = %q, want 0.4.2", ver)
	}
	found, ok := migrate.FindLegacyRoot(filepath.Join(legacy, "app"))
	if !ok || found != legacy {
		t.Fatalf("子目录向上查找失败: %q, %v", found, ok)
	}
	// 一旦存在 egaproject.toml，不再判为旧工程
	putFile(t, legacy, config.ManifestFileName, "manifest_version = 1\n")
	if migrate.IsLegacyProject(legacy) {
		t.Fatal("存在 egaproject.toml 后不应判为旧工程")
	}
	if _, ok := migrate.FindLegacyRoot(filepath.Join(legacy, "app")); ok {
		t.Fatal("存在 egaproject.toml 后向上查找不应命中旧工程")
	}
}

func TestBuildPlanAndApplyMigratesCleanly(t *testing.T) {
	legacy := newLegacyProjectFixture(t)
	upstream := newUpstreamFixture(t)

	plan, err := migrate.BuildPlan(legacy, "v0.5.0", upstream)
	if err != nil {
		t.Fatalf("BuildPlan 失败: %v", err)
	}
	if plan.DefaultTarget != "robot" || len(plan.Targets) != 2 {
		t.Fatalf("目标推断异常: default=%q targets=%+v", plan.DefaultTarget, plan.Targets)
	}
	if len(plan.IncludeRewrites) != 2 {
		t.Fatalf("应精确命中 2 处 #include，实际 %+v", plan.IncludeRewrites)
	}
	for _, rm := range plan.RemovePaths {
		if strings.Contains(rm, "my_custom.yaml") {
			t.Fatalf("不应删除用户自定义场景: %v", plan.RemovePaths)
		}
	}

	result, err := migrate.Apply(plan, upstream)
	if err != nil {
		t.Fatalf("Apply 失败: %v", err)
	}
	if !result.GeneratedOK || result.RewrittenFiles != 1 {
		t.Fatalf("Apply 结果异常: %+v", result)
	}

	// 验证业务源码精确替换：只改了 #include 行，注释/变量/字符串字面量原封不动
	userSrc, err := os.ReadFile(filepath.Join(legacy, "app", "user.cpp"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(userSrc)
	for _, want := range []string{
		`#include "_egadapter/bsp/dwt.hpp"`,
		`#include "../_egadapter/algorithm/pid.hpp"`,
		`// 参考 _ega/bsp/dwt.hpp 的注释不应被替换`,
		`int use_ega_mode = 1;`,
		`const char* note = "_ega/text";`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("app/user.cpp 替换结果异常，缺少 %q：\n%s", want, text)
		}
	}

	// 验证旧残留已清理、自定义场景保留、新框架文件就位
	for _, gone := range []string{"_ega", "_tools", "ega.cmd", "AGENT.md", "VERSION", "config/schema", "bench/scenarios/dji-01.yaml", "config/targets/test.yaml"} {
		if _, err := os.Lstat(filepath.Join(legacy, filepath.FromSlash(gone))); !os.IsNotExist(err) {
			t.Errorf("旧路径 %s 应已被清理或重命名", gone)
		}
	}
	for _, kept := range []string{"egaproject.toml", "_egadapter/bsp/dwt.hpp", "_bench/scenarios/dji-01.yaml", "bench/scenarios/my_custom.yaml", "config/project.schema.yaml", "config/targets/bench.yaml"} {
		if _, err := os.Stat(filepath.Join(legacy, filepath.FromSlash(kept))); err != nil {
			t.Errorf("迁移后缺少 %s: %v", kept, err)
		}
	}

	// 用 doctor 验证迁移后的工程达到 0 Error
	report := doctor.Inspect(doctor.Options{Root: legacy, CLIVersion: "0.6.2", Required: true})
	for _, c := range report.Checks {
		if c.Status == doctor.Error {
			t.Fatalf("迁移后 doctor 仍报 Error: %+v", c)
		}
	}
}

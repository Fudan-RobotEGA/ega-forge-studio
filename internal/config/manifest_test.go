package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const validManifestSample = `
manifest_version = 1

[project]
name = "EGA-Forge"
type = "forge"
mcu = "stm32h723vgt6"
description = "测试项目"

[forge]
version = "0.5.0"
min_cli = "0.4.0"

[sync]
managed = ["_bench/", "_egadapter/", "CMakeLists.txt"]
exclude = []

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
`

func TestParseManifestValid(t *testing.T) {
	manifest, err := ParseManifest([]byte(validManifestSample), "egaproject.toml")
	if err != nil {
		t.Fatalf("ParseManifest 失败: %v", err)
	}
	if manifest.ManifestVersion != 1 {
		t.Fatalf("ManifestVersion = %d，期望 1", manifest.ManifestVersion)
	}
	if manifest.Project.Type != ProjectTypeForge {
		t.Fatalf("Project.Type = %q，期望 %q", manifest.Project.Type, ProjectTypeForge)
	}
	if manifest.Forge.Version != "0.5.0" || manifest.Forge.MinCLI != "0.4.0" {
		t.Fatalf("Forge = %+v", manifest.Forge)
	}
	if manifest.UpstreamURL() != DefaultUpstream {
		t.Fatalf("UpstreamURL = %q，期望 %q", manifest.UpstreamURL(), DefaultUpstream)
	}
	if manifest.Targets.Default != "robot" {
		t.Fatalf("Targets.Default = %q，期望 robot", manifest.Targets.Default)
	}
	if got := manifest.TargetNames(); !reflect.DeepEqual(got, []string{"bench", "robot"}) {
		t.Fatalf("TargetNames = %v，期望 [bench robot]", got)
	}
	bench, err := manifest.Target("bench")
	if err != nil {
		t.Fatalf("Target(bench) 失败: %v", err)
	}
	if bench.ResolvedVariant() != VariantBench || bench.Config != "config/targets/bench.yaml" || bench.Preset != "arm-bench" {
		t.Fatalf("bench target = %+v", bench)
	}
	if _, err := manifest.Target("unknown"); err == nil || !strings.Contains(err.Error(), "未在 egaproject.toml 中声明") {
		t.Fatalf("期望未声明目标报错，实际: %v", err)
	}
}

func TestParseManifestDefaultVariantAndUpstream(t *testing.T) {
	src := `
manifest_version = 1

[project]
name = "Hero"
type = "robot"

[forge]
version = "0.5.0"
min_cli = "0.4.0"
upstream = "https://example.com/custom/EGA-Forge"

[targets]
default = "hero"

[targets.hero]
config = "config/targets/hero.yaml"
generated_dir = "app/generated/"
preset = "arm-release"
`
	manifest, err := ParseManifest([]byte(src), "egaproject.toml")
	if err != nil {
		t.Fatalf("ParseManifest 失败: %v", err)
	}
	if manifest.UpstreamURL() != "https://example.com/custom/EGA-Forge" {
		t.Fatalf("UpstreamURL = %q", manifest.UpstreamURL())
	}
	hero, err := manifest.Target("hero")
	if err != nil {
		t.Fatalf("Target(hero) 失败: %v", err)
	}
	if hero.ResolvedVariant() != VariantCompetition {
		t.Fatalf("默认 variant 应为 competition，实际 %q", hero.ResolvedVariant())
	}
}

func TestParseManifestValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name:    "unsupported manifest_version",
			content: strings.Replace(validManifestSample, "manifest_version = 1", "manifest_version = 2", 1),
			wantErr: "manifest_version=2",
		},
		{
			name:    "invalid project type",
			content: strings.Replace(validManifestSample, `type = "forge"`, `type = "demo"`, 1),
			wantErr: "[project].type",
		},
		{
			name:    "invalid min_cli",
			content: strings.Replace(validManifestSample, `min_cli = "0.4.0"`, `min_cli = "latest"`, 1),
			wantErr: "[forge].min_cli",
		},
		{
			name:    "missing default target",
			content: strings.Replace(validManifestSample, `default = "robot"`, `default = "missing"`, 1),
			wantErr: "未在 [targets] 中声明",
		},
		{
			name:    "invalid target variant",
			content: strings.Replace(validManifestSample, `variant = "bench"`, `variant = "custom"`, 1),
			wantErr: "variant",
		},
		{
			name:    "path traversal in managed",
			content: strings.Replace(validManifestSample, `"_bench/"`, `"../outside/"`, 1),
			wantErr: "不能指向项目根目录之外",
		},
		{
			name:    "unknown field",
			content: validManifestSample + "\nunknown_top = true\n",
			wantErr: "未识别的字段",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseManifest([]byte(tc.content), "egaproject.toml")
			if err == nil {
				t.Fatalf("期望报错包含 %q，但解析成功", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("错误 = %q，期望包含 %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestManifestCheckMinCLIVersion(t *testing.T) {
	manifest, err := ParseManifest([]byte(validManifestSample), "egaproject.toml")
	if err != nil {
		t.Fatal(err)
	}

	for _, okVersion := range []string{"", "dev", "dev-1234", "0.4.0", "v0.4.0", "0.5.2", "v1.0.0"} {
		if err := manifest.CheckMinCLIVersion(okVersion); err != nil {
			t.Fatalf("CheckMinCLIVersion(%q) 期望通过，实际失败: %v", okVersion, err)
		}
	}

	for _, oldVersion := range []string{"0.3.9", "v0.3.0", "0.0.1"} {
		err := manifest.CheckMinCLIVersion(oldVersion)
		if err == nil || !strings.Contains(err.Error(), "min_cli=0.4.0") {
			t.Fatalf("CheckMinCLIVersion(%q) 期望因 min_cli 拦截，实际: %v", oldVersion, err)
		}
	}
}

func TestLoadFromManifestDrivesVariantAndGeneratedDir(t *testing.T) {
	root := t.TempDir()
	manifestSrc := `
manifest_version = 1

[project]
name = "CustomBot"
type = "robot"

[forge]
version = "0.5.0"
min_cli = "0.4.0"

[targets]
default = "hero"

[targets.hero]
variant = "competition"
config = "config/targets/hero.yaml"
generated_dir = "app/custom_gen/"
preset = "arm-release"

[targets.rig]
variant = "bench"
config = "config/targets/rig.yaml"
generated_dir = "bench/custom_gen/"
preset = "arm-bench"
`
	if err := os.WriteFile(ManifestPath(root), []byte(manifestSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	targetsDir := filepath.Join(root, "config", "targets")
	if err := os.MkdirAll(targetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	minimalYAML := "schema_version: 1\ndevices: {}\n"
	if err := os.WriteFile(filepath.Join(targetsDir, "hero.yaml"), []byte(minimalYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetsDir, "rig.yaml"), []byte(minimalYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// 空 target 默认解析到 [targets].default（hero）。
	heroCfg, err := Load(root, "")
	if err != nil {
		t.Fatalf("Load 默认目标失败: %v", err)
	}
	if heroCfg.Target != "hero" || heroCfg.IsBench() {
		t.Fatalf("heroCfg = target=%q bench=%v", heroCfg.Target, heroCfg.IsBench())
	}
	if got := GeneratedDir(heroCfg); got != filepath.Join(root, "app", "custom_gen") {
		t.Fatalf("hero GeneratedDir = %q", got)
	}
	if len(OutputFiles(heroCfg)) <= 3 {
		t.Fatalf("competition 变体应生成完整比赛固件头文件集合，实际 %d 个", len(OutputFiles(heroCfg)))
	}

	// 非 "test" 命名的 bench 变体目标也应走 bench 生成集合与自定义 generated_dir。
	rigCfg, err := Load(root, "rig")
	if err != nil {
		t.Fatalf("Load(rig) 失败: %v", err)
	}
	if !rigCfg.IsBench() {
		t.Fatal("rig 应识别为 bench 变体")
	}
	if got := GeneratedDir(rigCfg); got != filepath.Join(root, "bench", "custom_gen") {
		t.Fatalf("rig GeneratedDir = %q", got)
	}
	rigFiles := OutputFiles(rigCfg)
	if len(rigFiles) != 3 {
		t.Fatalf("bench 变体应生成 3 个头文件，实际 %d 个", len(rigFiles))
	}

	// 未在 egaproject.toml 声明的目标直接报错。
	if _, err := Load(root, "unknown"); err == nil || !strings.Contains(err.Error(), "未在 egaproject.toml 中声明") {
		t.Fatalf("期望未声明目标报错，实际: %v", err)
	}
}

func TestUpdateManifestForgeVersionPreservesComments(t *testing.T) {
	root := t.TempDir()
	original := "# 顶部注释\nmanifest_version = 1\n\n[project]\nname = \"Hero\"\ntype = \"robot\"\n\n[forge]\n# 版本注释\nversion = \"0.4.2\" # 行尾注释\nmin_cli = \"0.4.0\"\n\n[targets]\ndefault = \"robot\"\n\n[targets.robot]\nvariant = \"competition\"\nconfig = \"config/targets/robot.yaml\"\ngenerated_dir = \"app/generated/\"\npreset = \"arm-release\"\n"
	if err := os.WriteFile(ManifestPath(root), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := UpdateManifestForgeVersion(root, "v0.5.0"); err != nil {
		t.Fatalf("UpdateManifestForgeVersion 失败: %v", err)
	}
	raw, err := os.ReadFile(ManifestPath(root))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "# 顶部注释") || !strings.Contains(text, "# 版本注释") || !strings.Contains(text, `version = "0.5.0" # 行尾注释`) {
		t.Fatalf("回写版本后未保留注释或版本错误:\n%s", text)
	}
	loaded, err := LoadManifest(root)
	if err != nil {
		t.Fatalf("回写后重新解析失败: %v", err)
	}
	if loaded.Forge.Version != "0.5.0" {
		t.Fatalf("Forge.Version = %q，期望 0.5.0", loaded.Forge.Version)
	}
}

func TestUpdateManifestForInit(t *testing.T) {
	root := t.TempDir()
	original := strings.Join([]string{
		"# 顶部注释",
		"manifest_version = 1",
		"",
		"[project]",
		`name = "EGA-Forge"`,
		`type = "forge"`,
		`mcu = "stm32h723vgt6"`,
		`description = "默认模板描述"`,
		"",
		"[forge]",
		`version = "0.5.0"`,
		`min_cli = "0.4.0"`,
		`# upstream = "https://github.com/Fudan-RobotEGA/EGA-Forge"`,
		"",
		"[targets]",
		`default = "robot"`,
		"",
		"[targets.robot]",
		`variant = "competition"`,
		`config = "config/targets/robot.yaml"`,
		`generated_dir = "app/generated/"`,
		`preset = "arm-release"`,
		"",
	}, "\n")
	if err := os.WriteFile(ManifestPath(root), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	desc := `2026 "步兵" 固件`
	err := UpdateManifestForInit(root, ManifestInitUpdate{
		Name:         "infantry-2026",
		Type:         ProjectTypeRobot,
		MCU:          "stm32h723zgt6",
		Description:  &desc,
		ForgeVersion: "v0.5.2",
		Upstream:     "https://github.com/CustomOrg/EGA-Forge",
	})
	if err != nil {
		t.Fatalf("UpdateManifestForInit 失败: %v", err)
	}

	raw, err := os.ReadFile(ManifestPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "# 顶部注释") {
		t.Fatalf("未保留原注释:\n%s", string(raw))
	}

	loaded, err := LoadManifest(root)
	if err != nil {
		t.Fatalf("更新后解析失败: %v", err)
	}
	if loaded.Project.Name != "infantry-2026" || loaded.Project.Type != ProjectTypeRobot {
		t.Fatalf("Project = %+v", loaded.Project)
	}
	if loaded.Project.MCU != "stm32h723zgt6" || loaded.Project.Description != desc {
		t.Fatalf("MCU/Description = %+v", loaded.Project)
	}
	if loaded.Forge.Version != "0.5.2" || loaded.Forge.Upstream != "https://github.com/CustomOrg/EGA-Forge" {
		t.Fatalf("Forge = %+v", loaded.Forge)
	}

	// 清空 description 并校验非法 type 被拒绝。
	empty := ""
	if err := UpdateManifestForInit(root, ManifestInitUpdate{Description: &empty}); err != nil {
		t.Fatalf("清空 description 失败: %v", err)
	}
	loaded, err = LoadManifest(root)
	if err != nil || loaded.Project.Description != "" {
		t.Fatalf("清空后 Description = %q, err = %v", loaded.Project.Description, err)
	}
	if err := UpdateManifestForInit(root, ManifestInitUpdate{Type: "invalid"}); err == nil {
		t.Fatal("非法 type 应报错")
	}
}

func TestUpdateManifestForInitPrefersActiveUpstreamOverComment(t *testing.T) {
	root := t.TempDir()
	original := strings.Join([]string{
		"manifest_version = 1",
		"",
		"[project]",
		`name = "EGA-Forge"`,
		`type = "forge"`,
		"",
		"[forge]",
		`version = "0.5.0"`,
		`min_cli = "0.4.0"`,
		`# upstream = "https://github.com/Fudan-RobotEGA/EGA-Forge"`,
		`upstream = "https://github.com/OldOrg/EGA-Forge"`,
		"",
		"[targets]",
		`default = "robot"`,
		"",
		"[targets.robot]",
		`variant = "competition"`,
		`config = "config/targets/robot.yaml"`,
		`generated_dir = "app/generated/"`,
		`preset = "arm-release"`,
		"",
	}, "\n")
	if err := os.WriteFile(ManifestPath(root), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	err := UpdateManifestForInit(root, ManifestInitUpdate{
		Type:     ProjectTypeRobot,
		Upstream: "https://github.com/NewOrg/EGA-Forge",
	})
	if err != nil {
		t.Fatalf("存在注释示例与生效 upstream 时更新失败: %v", err)
	}
	raw, err := os.ReadFile(ManifestPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `# upstream = "https://github.com/Fudan-RobotEGA/EGA-Forge"`) {
		t.Fatalf("不应取消注释示例行:\n%s", string(raw))
	}
	loaded, err := LoadManifest(root)
	if err != nil || loaded.Forge.Upstream != "https://github.com/NewOrg/EGA-Forge" {
		t.Fatalf("加载更新后的 upstream 失败: loaded=%+v err=%v", loaded, err)
	}
}

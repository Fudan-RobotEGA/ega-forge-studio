package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/config"
)

// 根据 egaproject.toml 的目标配置解析 release / debug 预设，不再硬编码 target 名称。
func TestFirmwarePreset(t *testing.T) {
	robot := config.TargetManifest{
		Name:        "hero",
		Variant:     config.VariantCompetition,
		Preset:      "arm-release",
		DebugPreset: "arm-debug",
	}
	bench := config.TargetManifest{
		Name:    "bench",
		Variant: config.VariantBench,
		Preset:  "arm-bench",
	}
	cases := []struct {
		target  config.TargetManifest
		profile string
		want    string
	}{
		{robot, "release", "arm-release"},
		{robot, "debug", "arm-debug"},
		{bench, "release", "arm-bench"},
	}
	for _, c := range cases {
		got, err := firmwarePreset(c.target, c.profile)
		if err != nil {
			t.Fatalf("%s/%s: %v", c.target.Name, c.profile, err)
		}
		if got != c.want {
			t.Fatalf("%s/%s: got %q want %q", c.target.Name, c.profile, got, c.want)
		}
	}
	if _, err := firmwarePreset(robot, "fast"); err == nil {
		t.Fatal("未知配置应报错")
	}
	if _, err := firmwarePreset(bench, "debug"); err == nil || !strings.Contains(err.Error(), "debug_preset") {
		t.Fatalf("未配置 debug_preset 的目标应报错，实际: %v", err)
	}
}

func TestDefaultBenchTarget(t *testing.T) {
	manifest, err := config.ParseManifest([]byte(`
manifest_version = 1

[project]
name = "Demo"
type = "robot"

[forge]
version = "0.5.0"
min_cli = "0.4.0"

[targets]
default = "hero"

[targets.hero]
variant = "competition"
config = "config/targets/hero.yaml"
generated_dir = "app/generated/"
preset = "arm-release"

[targets.rig]
variant = "bench"
config = "config/targets/rig.yaml"
generated_dir = "bench/generated/"
preset = "arm-bench"
`), "egaproject.toml")
	if err != nil {
		t.Fatal(err)
	}
	got, err := defaultBenchTarget(manifest)
	if err != nil {
		t.Fatalf("defaultBenchTarget 失败: %v", err)
	}
	if got != "rig" {
		t.Fatalf("defaultBenchTarget = %q，期望 rig", got)
	}
}

func TestResolveCMakePresetBinaryDir(t *testing.T) {
	root := t.TempDir()
	presetsJSON := `{
  "version": 6,
  "configurePresets": [
    {
      "name": "arm-base",
      "hidden": true,
      "binaryDir": "${sourceDir}/out/${presetName}"
    },
    {
      "name": "arm-release",
      "inherits": "arm-base"
    },
    {
      "name": "arm-debug",
      "inherits": ["arm-base"],
      "binaryDir": "custom-build/${presetName}"
    },
    {
      "name": "arm-bench"
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(root, "CMakePresets.json"), []byte(presetsJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := resolveCMakePresetBinaryDir(root, "arm-release")
	if err != nil {
		t.Fatalf("arm-release 解析失败: %v", err)
	}
	want := filepath.Join(root, "out", "arm-release")
	if got != want {
		t.Fatalf("arm-release binaryDir = %q，期望 %q", got, want)
	}

	got, err = resolveCMakePresetBinaryDir(root, "arm-debug")
	if err != nil {
		t.Fatalf("arm-debug 解析失败: %v", err)
	}
	want = filepath.Join(root, "custom-build", "arm-debug")
	if got != want {
		t.Fatalf("arm-debug binaryDir = %q，期望 %q", got, want)
	}

	// 未声明 binaryDir 时回退到 build/<preset>。
	got, err = resolveCMakePresetBinaryDir(root, "arm-bench")
	if err != nil {
		t.Fatalf("arm-bench 解析失败: %v", err)
	}
	want = filepath.Join(root, "build", "arm-bench")
	if got != want {
		t.Fatalf("arm-bench binaryDir = %q，期望 %q", got, want)
	}

	// hidden preset 或未知 preset 应报错并列出可用 preset。
	if _, err := resolveCMakePresetBinaryDir(root, "arm-base"); err == nil || !strings.Contains(err.Error(), "arm-release") {
		t.Fatalf("hidden preset 应报错并列出可用 preset，实际: %v", err)
	}
	if _, err := resolveCMakePresetBinaryDir(root, "nonexistent"); err == nil || !strings.Contains(err.Error(), "可用预设") {
		t.Fatalf("未知 preset 应报错并列出可用 preset，实际: %v", err)
	}

	// CMakeUserPresets.json 可覆盖同名 preset。
	userJSON := `{
  "version": 6,
  "configurePresets": [
    {
      "name": "arm-release",
      "binaryDir": "${sourceDir}/user-build/${presetName}"
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(root, "CMakeUserPresets.json"), []byte(userJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err = resolveCMakePresetBinaryDir(root, "arm-release")
	if err != nil {
		t.Fatalf("CMakeUserPresets.json 覆盖解析失败: %v", err)
	}
	want = filepath.Join(root, "user-build", "arm-release")
	if got != want {
		t.Fatalf("user preset binaryDir = %q，期望 %q", got, want)
	}
}

func TestResolveCMakePresetBinaryDirMissingFile(t *testing.T) {
	if _, err := resolveCMakePresetBinaryDir(t.TempDir(), "arm-release"); err == nil || !strings.Contains(err.Error(), "CMakePresets.json") {
		t.Fatalf("缺少 CMakePresets.json 时应明确报错，实际: %v", err)
	}
}

func TestResolveFirmwareArtifact(t *testing.T) {
	binaryDir := t.TempDir()
	binDir := filepath.Join(binaryDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 构建目录为空时应提示先 build 或 --file。
	if _, err := resolveFirmwareArtifact(binaryDir, ""); err == nil || !strings.Contains(err.Error(), "ega firmware build") {
		t.Fatalf("空构建目录应提示 build，实际: %v", err)
	}

	// 存在其他可烧录文件但没有默认 EGAForge 时，不静默替换，而是列出候选并提示 --file。
	otherELF := filepath.Join(binDir, "MyRobot")
	if err := os.WriteFile(otherELF, []byte{0x7f, 'E', 'L', 'F', 0, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	heroHex := filepath.Join(binDir, "hero.hex")
	if err := os.WriteFile(heroHex, []byte(":00000001FF\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mapFile := filepath.Join(binDir, "EGAForge.map")
	if err := os.WriteFile(mapFile, []byte("linker map"), 0o644); err != nil {
		t.Fatal(err)
	}
	rawBin := filepath.Join(binDir, "EGAForge.bin")
	if err := os.WriteFile(rawBin, []byte{0x00, 0x01, 0x02, 0x03}, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := resolveFirmwareArtifact(binaryDir, "")
	if err == nil {
		t.Fatal("缺少默认 EGAForge 时不应静默选中其他文件")
	}
	msg := err.Error()
	if !strings.Contains(msg, otherELF) || !strings.Contains(msg, heroHex) || !strings.Contains(msg, "--file") {
		t.Fatalf("错误提示应列出可烧录候选与 --file 说明，实际:\n%s", msg)
	}
	if strings.Contains(msg, mapFile) || strings.Contains(msg, rawBin) {
		t.Fatalf("不应把 .map 或裸 .bin 文件列为可烧录候选，实际:\n%s", msg)
	}

	// 存在默认 EGAForge 时直接命中。
	defaultArtifact := filepath.Join(binDir, defaultFirmwareArtifactName)
	if err := os.WriteFile(defaultArtifact, []byte{0x7f, 'E', 'L', 'F', 0, 0}, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := resolveFirmwareArtifact(binaryDir, "")
	if err != nil {
		t.Fatalf("默认 EGAForge 解析失败: %v", err)
	}
	if got != defaultArtifact {
		t.Fatalf("artifact = %q，期望 %q", got, defaultArtifact)
	}

	// 显式传入 --file（相对路径）应返回绝对路径。
	t.Chdir(binaryDir)
	got, err = resolveFirmwareArtifact("", filepath.Join("bin", "hero.hex"))
	if err != nil {
		t.Fatalf("--file 解析失败: %v", err)
	}
	if !filepath.IsAbs(got) || got != heroHex {
		t.Fatalf("--file = %q，期望 %q", got, heroHex)
	}

	// --file 指向不存在的文件或目录应报错。
	if _, err := resolveFirmwareArtifact("", filepath.Join("bin", "missing.elf")); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("不存在的 --file 应报错，实际: %v", err)
	}
	if _, err := resolveFirmwareArtifact("", binDir); err == nil || !strings.Contains(err.Error(), "目录") {
		t.Fatalf("目录 --file 应报错，实际: %v", err)
	}
}

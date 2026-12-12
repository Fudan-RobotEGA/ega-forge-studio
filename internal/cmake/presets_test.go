package cmake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndResolvePresets(t *testing.T) {
	root := t.TempDir()
	projectPresets := `{
  "version": 6,
  "configurePresets": [
    {
      "name": "base",
      "hidden": true,
      "binaryDir": "${sourceDir}/build/${presetName}",
      "toolchainFile": "${sourceDir}/_cmake/arm.cmake",
      "cacheVariables": {
        "EGA_FIRMWARE_VARIANT": "competition"
      }
    },
    {
      "name": "release",
      "inherits": "base",
      "cacheVariables": {
        "EGA_CONFIG_TARGET": {"type": "STRING", "value": "hero"}
      }
    },
    {
      "name": "diamond",
      "inherits": ["release", "base"]
    },
    {
      "name": "cycle-a",
      "inherits": "cycle-b"
    },
    {
      "name": "cycle-b",
      "inherits": "cycle-a"
    }
  ],
  "buildPresets": [
    {"name": "release", "configurePreset": "release"},
    {"name": "diamond", "configurePreset": "diamond"}
  ]
}`
	userPresets := `{
  "version": 6,
  "configurePresets": [
    {
      "name": "release",
      "inherits": "base",
      "cacheVariables": {
        "EGA_CONFIG_TARGET": "override-target"
      }
    }
  ]
}`
	if err := os.WriteFile(filepath.Join(root, "CMakePresets.json"), []byte(projectPresets), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "CMakeUserPresets.json"), []byte(userPresets), 0644); err != nil {
		t.Fatal(err)
	}

	p, err := Load(root)
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}

	cfg, err := p.Configure("release")
	if err != nil {
		t.Fatalf("Configure(release) 失败: %v", err)
	}
	if cfg.Target != "override-target" || cfg.Variant != "competition" {
		t.Fatalf("用户预设覆盖或继承异常: %+v", cfg)
	}
	if cfg.BinaryDir != filepath.Join(root, "build", "release") {
		t.Fatalf("BinaryDir 展开错误: %s", cfg.BinaryDir)
	}
	if cfg.ToolchainFile != filepath.ToSlash(filepath.Join(root, "_cmake/arm.cmake")) && cfg.ToolchainFile != root+"/_cmake/arm.cmake" {
		t.Fatalf("ToolchainFile 展开错误: %s", cfg.ToolchainFile)
	}

	if _, err := p.Configure("diamond"); err != nil {
		t.Fatalf("菱形继承不应失败: %v", err)
	}
	if _, err := p.Configure("base"); err == nil {
		t.Fatal("隐藏预设不应直接可用")
	}
	if _, err := p.Configure("cycle-a"); err == nil || !strings.Contains(err.Error(), "循环继承") {
		t.Fatalf("循环继承应报错: %v", err)
	}
	if buildCfg, err := p.BuildConfiguration("release"); err != nil || buildCfg != "release" {
		t.Fatalf("BuildConfiguration(release) = %q, %v", buildCfg, err)
	}
}

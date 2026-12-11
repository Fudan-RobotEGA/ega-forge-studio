package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScaffoldCreatesOnlyMissingFiles(t *testing.T) {
	work := t.TempDir()
	appDirectory := filepath.Join(work, "app")
	if err := os.MkdirAll(appDirectory, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(appDirectory, "main.cpp.template"), []byte("// template\n"), 0o644); err != nil {
		t.Fatalf("写入模板失败: %v", err)
	}

	created, err := ScaffoldProject(work)
	if err != nil {
		t.Fatalf("补齐模板失败: %v", err)
	}
	if len(created) != len(scaffoldFiles)+1 {
		t.Errorf("应创建 %d 个文件，实际 %d", len(scaffoldFiles)+1, len(created))
	}
	again, err := ScaffoldProject(work)
	if err != nil {
		t.Fatalf("二次补齐失败: %v", err)
	}
	if len(again) != 0 {
		t.Errorf("重复补齐不应再创建文件，实际 %d", len(again))
	}
	robotHeader, err := os.ReadFile(filepath.Join(appDirectory, "robot.hpp"))
	if err != nil {
		t.Fatalf("读取 robot.hpp 失败: %v", err)
	}
	if !strings.Contains(string(robotHeader), "EGA_ROBOT_DEVICE_MEMBERS") {
		t.Error("robot.hpp 模板内容不符")
	}
}

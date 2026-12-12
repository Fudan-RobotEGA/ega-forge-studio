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
	mainSource, err := os.ReadFile(filepath.Join(appDirectory, "main.cpp"))
	if err != nil {
		t.Fatalf("读取 main.cpp 失败: %v", err)
	}
	if string(mainSource) != "// template\n" {
		t.Errorf("存在磁盘 main.cpp.template 时应优先使用磁盘模板，实际为 %q", string(mainSource))
	}
}

func TestScaffoldFallsBackToEmbeddedMainTemplate(t *testing.T) {
	work := t.TempDir()

	created, err := ScaffoldProject(work)
	if err != nil {
		t.Fatalf("无磁盘 main.cpp.template 时应回退内置模板，实际报错: %v", err)
	}
	if len(created) != len(scaffoldFiles)+1 {
		t.Errorf("应创建 %d 个文件，实际 %d", len(scaffoldFiles)+1, len(created))
	}
	mainSource, err := os.ReadFile(filepath.Join(work, "app", "main.cpp"))
	if err != nil {
		t.Fatalf("读取 main.cpp 失败: %v", err)
	}
	if !strings.Contains(string(mainSource), "ega::runtime::init()") ||
		!strings.Contains(string(mainSource), "ega::app::tasks::start()") {
		t.Errorf("内置 main.cpp 模板内容不符: %q", string(mainSource))
	}
	again, err := ScaffoldProject(work)
	if err != nil {
		t.Fatalf("二次补齐失败: %v", err)
	}
	if len(again) != 0 {
		t.Errorf("重复补齐不应再创建文件，实际 %d", len(again))
	}
}

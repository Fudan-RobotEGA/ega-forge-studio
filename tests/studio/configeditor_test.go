package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/src/core/config"
)

const (
	robotConfigSource = "../../tests/data/project/config/targets/robot.yaml"
	testConfigSource  = "../../tests/data/project/config/targets/test.yaml"
)

// withDmBlock 在 devices 段末尾插入一台 DM 电机。DM 的 tx_id 是自由取值，
// 适合验证按值改写；DJI 的控制帧与反馈 ID 绑定，改了就非法。
// 设备名与收发 ID 都避开项目配置可能用到的值，插入不会与已有设备冲突。
func withDmBlock(t *testing.T, source string) string {
	t.Helper()
	marker := "\ndebug:"
	index := strings.Index(source, marker)
	if index < 0 {
		t.Fatalf("robot.yaml 里找不到 debug 段")
	}
	return source[:index] + "\n  dmedit:\n    type: dm_motor\n    port: can2\n    tx_id: 0x0e8\n" +
		"    rx_id: 0x0f8\n    model: dm6248p\n" + source[index:]
}

// newConfigEditorApp 在临时目录里放一份可写的配置副本，避免测试改到仓库里的文件。
func newConfigEditorApp(t *testing.T) (*App, string) {
	t.Helper()
	root := t.TempDir()
	targetDir := filepath.Join(root, "config", "targets")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	copies := [][2]string{
		{robotConfigSource, "robot.yaml"},
		{testConfigSource, "test.yaml"},
	}
	for _, copy := range copies {
		source, err := os.ReadFile(copy[0])
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", copy[0], err)
		}
		text := string(source)
		if copy[1] == "robot.yaml" {
			text = withDmBlock(t, text)
		}
		if err := os.WriteFile(filepath.Join(targetDir, copy[1]), []byte(text), 0o644); err != nil {
			t.Fatalf("写入 %s 失败: %v", copy[1], err)
		}
	}
	// robot.yaml 显式引用 config/fsm 下的状态机，副本里也要带上，
	// 否则校验会报「状态机文件不存在」。
	fsmSource := filepath.Join("..", "..", "tests", "data", "project", "config", "fsm")
	entries, err := os.ReadDir(fsmSource)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", fsmSource, err)
	}
	fsmDir := filepath.Join(root, "config", "fsm")
	if err := os.MkdirAll(fsmDir, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		source, readErr := os.ReadFile(filepath.Join(fsmSource, entry.Name()))
		if readErr != nil {
			t.Fatalf("读取 %s 失败: %v", entry.Name(), readErr)
		}
		if writeErr := os.WriteFile(filepath.Join(fsmDir, entry.Name()), source, 0o644); writeErr != nil {
			t.Fatalf("写入 %s 失败: %v", entry.Name(), writeErr)
		}
	}
	return &App{root: root}, root
}

func configEdit(path []string, value string) config.Edit {
	return config.Edit{Path: path, Value: []byte(value)}
}

// withAppFsmInclude 在临时项目里补一份 app/robot.hpp，像真实项目那样引用状态机
// 的生成头文件；移出引用时保存要靠它拦住。
//
// main.cpp.template 也一并放过去：脚手架生成 app/main.cpp 时要读它。
func withAppFsmInclude(t *testing.T, root string, names ...string) {
	t.Helper()
	directory := filepath.Join(root, "app")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatalf("创建 app 目录失败: %v", err)
	}
	source := "#pragma once\n\n"
	for _, name := range names {
		source += "#include \"generated/fsm_" + name + "_generated.hpp\"\n"
	}
	if err := os.WriteFile(filepath.Join(directory, "robot.hpp"), []byte(source), 0o644); err != nil {
		t.Fatalf("写入 app/robot.hpp 失败: %v", err)
	}
	template, err := os.ReadFile(filepath.Join("..", "..", "tests", "data", "project", "app", "main.cpp.template"))
	if err != nil {
		t.Fatalf("读取 main.cpp.template 失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "main.cpp.template"), template, 0o644); err != nil {
		t.Fatalf("写入 main.cpp.template 失败: %v", err)
	}
}

// generateRobot 在临时项目里先跑一次生成，让 app/generated/ 里有内容，
// 后面的「残留清理」才有东西可清。
func generateRobot(t *testing.T, root string) {
	t.Helper()
	loaded, err := config.Load(root, "robot")
	if err != nil {
		t.Fatalf("加载 robot.yaml 失败: %v", err)
	}
	if _, err := config.Generate(loaded, true); err != nil {
		t.Fatalf("生成失败: %v", err)
	}
}

func readConfigFile(t *testing.T, root, target string) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(root, "config", "targets", target+".yaml"))
	if err != nil {
		t.Fatalf("读取 %s.yaml 失败: %v", target, err)
	}
	return string(source)
}

func TestPreviewConfigKeepsDiskUntouched(t *testing.T) {
	app, root := newConfigEditorApp(t)
	before := readConfigFile(t, root, "robot")
	preview, err := app.PreviewConfig("robot", []config.Edit{configEdit([]string{"devices", "dmedit", "tx_id"}, "0x020")})
	if err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	if !preview.Changed {
		t.Error("改了发送 ID，预览应当标记为有改动")
	}
	if !strings.Contains(preview.Text, "tx_id: 0x020") {
		t.Errorf("预览文本未包含新发送 ID:\n%s", preview.Text)
	}
	if len(preview.Problems) > 0 || preview.ParseError != "" {
		t.Errorf("合法修改不该有问题: %v %q", preview.Problems, preview.ParseError)
	}
	if after := readConfigFile(t, root, "robot"); after != before {
		t.Error("预览不应写盘")
	}
}

func TestSaveConfigDetectsExternalChange(t *testing.T) {
	app, root := newConfigEditorApp(t)
	before := readConfigFile(t, root, "robot")
	result, err := app.SaveConfig("robot", "stale-revision", []config.Edit{configEdit([]string{"devices", "dmedit", "tx_id"}, "0x020")})
	if err != nil {
		t.Fatalf("保存调用失败: %v", err)
	}
	if result.Status != "conflict" {
		t.Errorf("状态 = %q，期望 conflict", result.Status)
	}
	if result.Text == "" {
		t.Error("冲突时也应带回将要写入的正文，供界面覆盖保存")
	}
	if after := readConfigFile(t, root, "robot"); after != before {
		t.Error("冲突不应写盘")
	}
}

func TestSaveConfigWritesAndRegenerates(t *testing.T) {
	app, root := newConfigEditorApp(t)
	snapshot, err := app.ConfigDocument("test")
	if err != nil {
		t.Fatalf("读取文档失败: %v", err)
	}
	result, err := app.SaveConfig("test", snapshot.Revision, []config.Edit{configEdit([]string{"devices", "dm_motor", "tx_id"}, "0x310")})
	if err != nil {
		t.Fatalf("保存调用失败: %v", err)
	}
	if result.Status != "saved" {
		t.Fatalf("状态 = %q，期望 saved（问题 %v，解析错误 %q）", result.Status, result.Problems, result.ParseError)
	}
	if result.Revision == "" || result.Revision == snapshot.Revision {
		t.Errorf("revision = %q，应当更新", result.Revision)
	}
	if !strings.Contains(readConfigFile(t, root, "test"), "tx_id: 0x310") {
		t.Error("磁盘上应写入新的发送 ID")
	}
	if len(result.Generated) == 0 {
		t.Error("保存后应当重新生成文件")
	}
	if result.GenerateError != "" {
		t.Errorf("生成失败: %v", result.GenerateError)
	}
}

func TestSaveConfigRejectsRemovingFsmUsedByApp(t *testing.T) {
	app, root := newConfigEditorApp(t)
	withAppFsmInclude(t, root, "chassis")
	before := readConfigFile(t, root, "robot")
	snapshot, err := app.ConfigDocument("robot")
	if err != nil {
		t.Fatalf("读取文档失败: %v", err)
	}
	// 把 chassis 移出引用：app/robot.hpp 还在 include 它，固件会编译不过。
	result, err := app.SaveConfig("robot", snapshot.Revision, []config.Edit{
		configEdit([]string{"fsm"}, `["gimbal"]`),
	})
	if err != nil {
		t.Fatalf("保存调用失败: %v", err)
	}
	if result.Status != "invalid" {
		t.Fatalf("状态 = %q，期望 invalid（问题 %v，解析错误 %q）", result.Status, result.Problems, result.ParseError)
	}
	found := false
	for _, problem := range result.Problems {
		if strings.Contains(problem.Message, "app/robot.hpp") {
			found = true
		}
	}
	if !found {
		t.Errorf("问题清单应当指出 app/robot.hpp 还在引用: %v", result.Problems)
	}
	if after := readConfigFile(t, root, "robot"); after != before {
		t.Error("保存被拒时不应写盘")
	}
}

func TestSaveConfigDropsUnusedFsmReference(t *testing.T) {
	app, root := newConfigEditorApp(t)
	withAppFsmInclude(t, root, "chassis")
	generateRobot(t, root)
	gimbalHeader := filepath.Join(root, "app", "generated", "fsm_gimbal_generated.hpp")
	if _, err := os.Stat(gimbalHeader); err != nil {
		t.Fatalf("生成之后应当有 gimbal 的头文件: %v", err)
	}
	snapshot, err := app.ConfigDocument("robot")
	if err != nil {
		t.Fatalf("读取文档失败: %v", err)
	}
	// gimbal 没有被 app 代码引用，移出引用应当放行，并把它的生成头文件一起清掉。
	result, err := app.SaveConfig("robot", snapshot.Revision, []config.Edit{
		configEdit([]string{"fsm"}, `["chassis"]`),
	})
	if err != nil {
		t.Fatalf("保存调用失败: %v", err)
	}
	if result.Status != "saved" {
		t.Fatalf("状态 = %q，期望 saved（问题 %v，解析错误 %q）", result.Status, result.Problems, result.ParseError)
	}
	if after := readConfigFile(t, root, "robot"); !strings.Contains(after, "- chassis") {
		t.Errorf("磁盘上的 fsm 段应当只剩 chassis:\n%s", after)
	}
	if _, err := os.Stat(gimbalHeader); !os.IsNotExist(err) {
		t.Error("移出引用后 gimbal 的生成头文件应当被清掉")
	}
	chassisHeader := filepath.Join(root, "app", "generated", "fsm_chassis_generated.hpp")
	if _, err := os.Stat(chassisHeader); err != nil {
		t.Errorf("chassis 的生成头文件应当保留: %v", err)
	}
	removed := false
	for _, path := range result.Removed {
		if strings.HasSuffix(filepath.ToSlash(path), "fsm_gimbal_generated.hpp") {
			removed = true
		}
	}
	if !removed {
		t.Errorf("清理清单应当包含 gimbal 的头文件: %v", result.Removed)
	}
}

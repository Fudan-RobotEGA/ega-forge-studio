package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/session"
)

func TestProjectRootPrecedence(t *testing.T) {
	_, root := newEditor(t, editorManifestText)
	t.Chdir(filepath.Join(root, "profiles"))
	t.Setenv("EGA_ROOT", "")
	if got, err := locateProject(""); err != nil || got != root {
		t.Fatalf("从子目录定位工程：%q %v", got, err)
	}
	fromEnv := t.TempDir()
	t.Setenv("EGA_ROOT", fromEnv)
	if got, err := locateProject(""); err != nil || got != fromEnv {
		t.Fatalf("未采用环境变量：%q %v", got, err)
	}
	app := appFromArgs([]string{"--root", "..", "--demo"})
	if got, err := locateProject(app.launchRoot); err != nil || got != root || !app.launchDemo {
		t.Fatalf("命令行根目录解析失败：%q %v", got, err)
	}
	if _, err := locateProject("missing"); err == nil || !strings.Contains(err.Error(), "--root") {
		t.Fatal("显式路径无效时不应回退")
	}
	if appFromArgs([]string{"--root="}).loadError == "" {
		t.Fatal("不接受空的 --root 参数")
	}
	if _, err := app.openProject(fromEnv); err == nil || !strings.Contains(err.Error(), config.ManifestFileName) {
		t.Fatalf("缺少清单应失败：%v", err)
	}
}

func TestStudioProjectVersionsAndChangedManifest(t *testing.T) {
	original := Version
	t.Cleanup(func() { Version = original })
	Version = "0.6.1"
	app, root := newEditor(t, editorManifestText)
	info := app.Project()
	if info.Name != "临时工程" || info.ForgeVersion != "0.9.0" || info.StudioVersion != Version ||
		info.MinCLI != "0.1.0" || info.DefaultTarget != "alpha" || info.EditTarget != "alpha" ||
		info.DebugTarget != "alpha" || len(info.Targets) != 2 || info.Targets[1].Variant != "bench" {
		t.Fatalf("工程摘要异常：%+v", info)
	}
	doc := editorSnapshot(t, app)
	editorWrite(t, root, config.ManifestFileName, strings.Replace(editorManifestText, "0.1.0", "0.7.0", 1))
	if _, err := app.Reload(); err == nil || !strings.Contains(err.Error(), "min_cli") {
		t.Fatalf("未执行版本检查：%v", err)
	}
	if _, err := app.SaveConfig(doc.Target, doc.Mapping, doc.Revision, editBaud(), ""); err == nil || editorRead(t, doc.Path) != editorSource {
		t.Fatal("版本变化后旧快照仍然可写")
	}
	editorWrite(t, root, config.ManifestFileName, "bad = [")
	if _, err := app.Reload(); err == nil || app.Project().DebugTarget != "alpha" {
		t.Fatal("非法清单不能替换已加载的工程")
	}
	Version = "dev"
	editorWrite(t, root, config.ManifestFileName, strings.Replace(editorManifestText, "0.1.0", "0.7.0", 1))
	if _, err := app.Reload(); err != nil {
		t.Fatal(err)
	}
	if result := saveEdits(t, app, doc, editBaud(), ""); result.Status == "saved" {
		t.Fatal("重载应使旧映射失效")
	}
}

func TestBrokenDefaultStillListsTargets(t *testing.T) {
	_, root := newEditor(t, editorManifestText)
	editorWrite(t, root, "profiles/first.yml", "broken: [")
	app := NewApp(false)
	info, err := app.openProject(root)
	if err != nil || info.LoadError == "" || info.DebugTarget != "" || len(info.Targets) != 2 {
		t.Fatalf("未保留损坏工程的可用目标：%+v %v", info, err)
	}
	if info, err = app.SetEditTarget("probe"); err != nil || info.LoadError != "" || info.EditTarget != "probe" {
		t.Fatalf("无法切换到可用配置：%+v %v", info, err)
	}
	if _, err = app.SetEditTarget("alpha"); err == nil || app.Project().EditTarget != "probe" {
		t.Fatal("切换失败后应保留原目标")
	}
}

func TestInvalidDebugConfigCanBeRepairedWithoutStartingSession(t *testing.T) {
	_, root := newEditor(t, editorManifestText)
	editorWrite(t, root, "profiles/first.yml", "schema_version: 1\ndebug:\n  messages: {telemetry: 999}\n")
	app := NewApp(false)
	info, err := app.openProject(root)
	if err != nil || info.EditTarget != "alpha" || info.DebugTarget != "" || info.LoadError == "" {
		t.Fatalf("非法调试配置仍应允许编辑：%+v %v", info, err)
	}
	if err := app.SetDemo(true); err == nil {
		t.Fatal("不能用非法消息表启动演示")
	}
	doc, err := app.ConfigDocument("alpha")
	if err != nil || len(doc.Problems) == 0 {
		t.Fatalf("未报告配置问题：%+v %v", doc, err)
	}
	fix := []config.Edit{{Path: []string{"debug", "messages", "telemetry"}, Value: []byte("112")}}
	result := saveEdits(t, app, doc, fix, "")
	if result.Status != "saved" || result.ReloadError != "" || app.Project().DebugTarget != "alpha" || app.Project().LoadError != "" {
		t.Fatalf("修复后未恢复默认调试目标：%+v", result)
	}
	editorWrite(t, root, "profiles/first.yml", "schema_version: 99\n")
	if _, err := app.Reload(); err == nil || app.Project().SchemaVersion != 1 {
		t.Fatal("重载无效配置时应保留已验证的会话")
	}
}

func TestBenchDefaultAndExplicitDebug(t *testing.T) {
	manifest := strings.Replace(editorManifestText, `default = "alpha"`, `default = "probe"`, 1)
	app, root := newEditor(t, manifest)
	if info := app.Project(); info.EditTarget != "probe" || info.DebugTarget != "" {
		t.Fatalf("Bench 默认目标不应自动选择调试固件：%+v", info)
	}
	if _, err := app.SetDebugTarget("probe"); err == nil {
		t.Fatal("不应使用 Bench 进行调试")
	}
	if info, err := app.SetDebugTarget("alpha"); err != nil || info.EditTarget != "probe" || info.DebugTarget != "alpha" {
		t.Fatalf("手动调试目标异常：%+v %v", info, err)
	}
	// 重载时移除原调试目标，保留仍然有效的编辑目标。
	editorWrite(t, root, config.ManifestFileName, manifest[:strings.Index(manifest, "[targets.alpha]")]+manifest[strings.Index(manifest, "[targets.probe]"):])
	info, err := app.Reload()
	if err != nil || info.DebugTarget != "" || info.EditTarget != "probe" || len(info.Targets) != 1 {
		t.Fatalf("仅 Bench 工程仍保留过期调试目标：%+v %v", info, err)
	}
	if err := app.SetDemo(true); err == nil || app.Demo() {
		t.Fatal("Bench 工程不能启动演示")
	}
	if _, err := app.DebugInfo(); err == nil {
		t.Fatal("未选择调试目标时不能访问旧会话")
	}
}

func TestEditingAndDebugSessionsAreIndependent(t *testing.T) {
	app, root := newEditor(t, editorManifestText)
	t.Cleanup(func() { app.shutdown(nil) })
	if err := app.SetDemo(true); err != nil {
		t.Fatal(err)
	}
	loop := app.demoDone
	if _, err := app.SetEditTarget("probe"); err != nil {
		t.Fatal(err)
	}
	changes := []config.Edit{{Path: []string{"host"}, Value: []byte(`{"baudrate":460800}`)}}
	if got := saveEdits(t, app, editorSnapshot(t, app), changes, ""); got.Status != "saved" || got.ReloadError != "" {
		t.Fatalf("Bench 配置保存失败：%+v", got)
	}
	if !app.Demo() || app.demoDone != loop || app.Project().ConfiguredBaudrate != 115200 {
		t.Fatal("更改其他配置不应影响调试")
	}
	if _, err := app.openProject(t.TempDir()); err == nil || app.Project().Root != root || app.demoDone != loop {
		t.Fatal("打开失败不应改变调试或编辑状态")
	}
	app.frames = []session.Frame{{MessageID: 33}}
	app.framesSent.Store(1)
	if _, err := app.SetDebugTarget(""); err != nil {
		t.Fatal(err)
	}
	if app.Demo() || app.status().Connected || len(app.frames) > 0 || app.EmittedFrames() != 0 {
		t.Fatal("切换后残留旧数据")
	}
	select {
	case <-loop:
	default:
		t.Fatal("演示循环未退出")
	}
}

func TestSharedConfigRefreshesDemo(t *testing.T) {
	manifest := editorManifestText + `
[targets.spare]
config = "profiles/first.yml"
generated_dir = "custom/spare"
preset = "spare"
`
	app, root := newEditor(t, manifest)
	t.Cleanup(func() { app.shutdown(nil) })
	editorWrite(t, root, "profiles/first.yml", editorSource+"  telemetry_fields:\r\n    speed: {type: float32}\r\n")
	if _, err := app.Reload(); err != nil {
		t.Fatal(err)
	}
	ids := make(chan uint8, 16)
	app.sink = func(event session.Event) {
		if event.Frame != nil && event.Frame.Decoded.Kind == "telemetry" {
			select {
			case ids <- event.Frame.MessageID:
			default:
			}
		}
	}
	expectID := func(want uint8) {
		t.Helper()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for {
			select {
			case got := <-ids:
				if got == want {
					return
				}
			case <-timer.C:
				t.Fatalf("没有收到消息 ID %#x", want)
			}
		}
	}
	if err := app.SetDemo(true); err != nil {
		t.Fatal(err)
	}
	expectID(0x70)
	if _, err := app.SetEditTarget("spare"); err != nil {
		t.Fatal(err)
	}
	result := saveEdits(t, app, editorSnapshot(t, app), []config.Edit{{Path: []string{"debug", "messages", "telemetry"}, Value: []byte("113")}}, "")
	if result.Status != "saved" || result.ReloadError != "" || !app.Demo() || app.Project().DebugTarget != "alpha" {
		t.Fatalf("共用文件没有刷新原调试目标：%+v", result)
	}
	expectID(0x71)
	if err := os.Remove(filepath.Join(root, "profiles/first.yml")); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SetDebugTarget("spare"); err == nil || !app.Demo() || app.Project().DebugTarget != "alpha" {
		t.Fatal("切换失败不应断开原会话")
	}
}

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"egaforge/studio/internal/config"
)

// 两个竞赛目标使用独立的 YAML 和输出目录，共享一份 Markdown。
func fsmProject(t *testing.T, referenced bool) (*App, string) {
	t.Helper()
	root := t.TempDir()
	put := func(rel, data string) {
		t.Helper()
		file := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(config.ManifestFileName, `manifest_version = 1
[project]
name = "test-fsm"
type = "robot"
[forge]
version = "1.0.0"
min_cli = "0.1.0"
[targets]
default = "hero"
[targets.hero]
config = "configs/a.yaml"
generated_dir = "app/generated"
preset = "arm"
[targets.beta]
config = "configs/b.yaml"
generated_dir = "app/other"
preset = "beta"
[targets.rig]
variant = "bench"
config = "configs/rig.yaml"
generated_dir = "bench/generated"
preset = "rig"
`)
	const base = "schema_version: 1\ndevices: {}\n"
	hero := base
	if referenced {
		hero += "fsm: [drive]\n"
	}
	put("configs/a.yaml", hero)
	put("configs/b.yaml", base+"fsm: [drive]\n")
	put("configs/rig.yaml", base)
	put("config/fsm/drive.md", fsmTemplate("drive"))
	app := NewApp(false)
	if _, err := app.openProject(root); err != nil {
		t.Fatal(err)
	}
	return app, root
}

func readFsmTestFile(t *testing.T, root, file string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, file))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func heroFsmList(t *testing.T, app *App) FsmList {
	t.Helper()
	list, err := app.FsmFiles("hero")
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func TestFsmSharedSaveOnlyGeneratesForCurrentReference(t *testing.T) {
	for _, referenced := range []bool{false, true} {
		app, root := fsmProject(t, referenced)
		list := heroFsmList(t, app)
		if len(list.Files) != 1 || list.Files[0].Referenced != referenced {
			t.Fatalf("引用状态错误：%+v", list)
		}
		view, err := app.FsmRead("drive")
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Replace(view.Text, "timeout(1000)", "timeout(1500)", 1)
		got, err := app.FsmSave("hero", list.Mapping, "drive", view.Revision, text, "")
		if err != nil || got.Status != "saved" || got.GenerateError != "" || !slices.Equal(got.AffectedTargets, []string{"beta"}) {
			t.Fatalf("保存共享状态机：%+v，%v", got, err)
		}
		if (len(got.Generated) != 0) != referenced || readFsmTestFile(t, root, view.Path) != text {
			t.Fatalf("生成状态与引用不符：%+v", got)
		}
		if _, err := os.Stat(filepath.Join(root, "app", "other")); !os.IsNotExist(err) {
			t.Fatal("不应写入另一个目标的输出目录")
		}
		if !referenced {
			if _, err := os.Stat(filepath.Join(root, "app")); !os.IsNotExist(err) {
				t.Fatal("未引用时仅应保存 Markdown")
			}
		}
	}
}

func TestFsmSaveRejectsInvalidOrOutdatedText(t *testing.T) {
	app, root := fsmProject(t, true)
	list := heroFsmList(t, app)
	view, err := app.FsmRead("drive")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ mapping, revision, text, status string }{
		{list.Mapping, view.Revision, "无效状态机", "invalid"},
		{list.Mapping, "stale", view.Text + "\n", "conflict"},
		{"old", view.Revision, view.Text + "\n", "conflict"},
	} {
		got, err := app.FsmSave("hero", tc.mapping, "drive", tc.revision, tc.text, "")
		if err != nil || got.Status != tc.status || readFsmTestFile(t, root, view.Path) != view.Text {
			t.Fatalf("应拒绝写盘：%+v，%v", got, err)
		}
	}
}

func TestFsmRepairUsesPendingMarkdown(t *testing.T) {
	app, root := fsmProject(t, true)
	if err := os.WriteFile(config.FsmFilePath(root, "drive"), []byte("缺失 Mermaid 块"), 0o644); err != nil {
		t.Fatal(err)
	}
	list := heroFsmList(t, app)
	view, err := app.FsmRead("drive")
	if err != nil || view.Summary.Error == "" {
		t.Fatalf("需要显示原文和解析错误：%+v，%v", view, err)
	}
	got, err := app.FsmSave("hero", list.Mapping, "drive", view.Revision, fsmTemplate("drive"), "")
	if err != nil || got.Status != "saved" || got.GenerateError != "" || len(got.Generated) == 0 {
		t.Fatalf("无法修复已引用的状态机：%+v，%v", got, err)
	}
}

func TestFsmReferencesProtectIncludesAndKeepUserActions(t *testing.T) {
	app, root := fsmProject(t, false)
	list := heroFsmList(t, app)
	other := readFsmTestFile(t, root, "configs/b.yaml")
	got, err := app.FsmSetReferenced("hero", list.Mapping, "drive", list.Revision, true, "")
	if err != nil || got.Status != "saved" || got.GenerateError != "" || got.WiringError != "" {
		t.Fatalf("引用失败：%+v，%v", got, err)
	}
	list = heroFsmList(t, app)
	actions := config.FsmActionsPath(root, "drive")
	if err := os.WriteFile(actions, []byte("#include \"generated/fsm_drive_generated.hpp\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	remove := func(token string) FsmResult {
		t.Helper()
		got, err := app.FsmSetReferenced("hero", list.Mapping, "drive", list.Revision, false, token)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if blocked := remove(""); blocked.Status != "invalid" || !strings.Contains(blocked.Message, "app/fsm/drive_actions.hpp") {
		t.Fatalf("未拦住源码引用：%+v", blocked)
	}
	const custom = "// 已实现，契约见 fsm_drive_generated.hpp\n"
	if err := os.WriteFile(actions, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	got = remove("")
	if got.Status == "confirm" {
		got = remove(got.Confirmation)
	}
	if got.Status != "saved" || got.GenerateError != "" || got.WiringError != "" {
		t.Fatalf("取消引用失败：%+v", got)
	}
	if _, err := os.Stat(config.FsmGeneratedPath(root, "drive")); !os.IsNotExist(err) {
		t.Fatal("生成器应清理无用头文件")
	}
	if readFsmTestFile(t, root, "app/fsm/drive_actions.hpp") != custom || readFsmTestFile(t, root, "configs/b.yaml") != other {
		t.Fatal("不应修改动作实现或其他目标的 YAML")
	}
}

func TestFsmCreateChecksRevisionAndCleanupBeforeWriting(t *testing.T) {
	app, root := fsmProject(t, false)
	list := heroFsmList(t, app)
	if got, err := app.FsmCreate("hero", list.Mapping, "robots", list.Revision, ""); err != nil || got.Status != "invalid" {
		t.Fatalf("不能新建与聚合头重名的状态机：%+v %v", got, err)
	}
	if _, err := os.Stat(config.FsmFilePath(root, "robots")); !os.IsNotExist(err) {
		t.Fatal("保留名不应落盘")
	}
	reserved := []config.Edit{{Path: []string{"fsm"}, Value: []byte(`["robots"]`)}}
	if result := saveEdits(t, app, editorSnapshot(t, app), reserved, ""); result.Status != "invalid" || len(result.Problems) == 0 || !strings.Contains(result.Problems[0].Message, "聚合头") {
		t.Fatalf("不能引用与聚合头重名的状态机：%+v", result)
	}
	create := func(revision, token string) FsmResult {
		t.Helper()
		got, err := app.FsmCreate("hero", list.Mapping, "new_machine", revision, token)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := create("stale", ""); got.Status != "conflict" {
		t.Fatalf("未拦截过期版本：%+v", got)
	}
	dir := filepath.Join(root, "app", "generated")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("旧文件"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := create(list.Revision, "")
	if got.Status != "confirm" || got.Confirmation == "" || len(got.Warnings) == 0 {
		t.Fatalf("新建前应提示清理：%+v", got)
	}
	if _, err := os.Stat(config.FsmFilePath(root, "new_machine")); !os.IsNotExist(err) || heroFsmList(t, app).Revision != list.Revision {
		t.Fatal("确认前不应新建文件或修改 YAML")
	}
	got = create(list.Revision, got.Confirmation)
	if got.Status != "saved" || got.GenerateError != "" || got.WiringError != "" || len(got.Generated) == 0 {
		t.Fatalf("新建失败：%+v", got)
	}
	if !strings.Contains(readFsmTestFile(t, root, "configs/a.yaml"), "new_machine") {
		t.Fatal("未登记到当前目标")
	}
}

func TestFsmBenchCannotWrite(t *testing.T) {
	app, root := fsmProject(t, false)
	if _, err := app.SetEditTarget("rig"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.FsmFiles("rig"); err == nil {
		t.Fatal("Bench 不应列出状态机")
	}
	if _, err := app.FsmCreate("rig", app.editMapping(), "new_machine", "unused", ""); err == nil {
		t.Fatal("Bench 不应允许创建状态机")
	}
	if _, err := os.Stat(config.FsmFilePath(root, "new_machine")); !os.IsNotExist(err) {
		t.Fatal("拒绝时不应写盘")
	}
}

func TestFsmCustomDirectoryLeavesOtherHeadersAndWiringAlone(t *testing.T) {
	app, root := fsmProject(t, true)
	hero, err := config.Load(root, "hero")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Generate(hero, true); err != nil {
		t.Fatal(err)
	}
	header := readFsmTestFile(t, root, "app/generated/fsm_drive_generated.hpp")
	if _, err := app.SetEditTarget("beta"); err != nil {
		t.Fatal(err)
	}
	list, err := app.FsmFiles("beta")
	if err != nil {
		t.Fatal(err)
	}
	got, err := app.FsmSetReferenced("beta", list.Mapping, "drive", list.Revision, false, "")
	if err != nil || got.Status != "saved" || got.GenerateError != "" || got.WiringError == "" {
		t.Fatalf("自定义目录应提示应用侧接线冲突：%+v，%v", got, err)
	}
	if !strings.Contains(got.WiringError, "app/") {
		t.Fatalf("接线问题应指出具体文件：%s", got.WiringError)
	}
	if readFsmTestFile(t, root, "app/generated/fsm_drive_generated.hpp") != header {
		t.Fatal("取消自定义目录下的引用不应修改另一目标的头文件")
	}
	if strings.Contains(readFsmTestFile(t, root, "app/other/fsm_robots_generated.hpp"), "fsm_drive_generated.hpp") {
		t.Fatal("当前目标不应再聚合已移除的状态机")
	}
}

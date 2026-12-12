package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/session"
)

func TestGenerateKeepsCommentedWiringAndDebugData(t *testing.T) {
	app, root := fsmProject(t, true)
	t.Cleanup(func() { app.shutdown(nil) })
	robot := strings.Replace(wiringRobot, "#pragma once", "#pragma once\n# include \"generated/fsm_robots_generated.hpp\" // 保留", 1)
	robot = strings.Replace(robot, "EGA_ROBOT_DEVICE_MEMBERS", "EGA_ROBOT_DEVICE_MEMBERS\n        EGA_ROBOT_FSM_MEMBERS /* 已接线 */", 1)
	update := strings.Replace(wiringUpdate, "// 业务逻辑写在这里。", "ega::generated::fsm::step( robot,\n            context, context.cycle.dt ); // 每周期一次", 1)
	editorWrite(t, root, config.FsmRobotHeader, robot)
	editorWrite(t, root, config.FsmUpdateSource, update)
	if err := app.SetDemo(true); err != nil {
		t.Fatal(err)
	}
	loop := app.demoDone
	app.framesSent.Store(17)
	app.frames = []session.Frame{{MessageID: 112}}
	doc := editorSnapshot(t, app)
	for range 2 {
		result := saveEdits(t, app, doc, nil, "")
		if result.Status != "saved" || result.GenerateError != "" || result.WiringError != "" {
			t.Fatalf("普通生成错误：%+v", result)
		}
	}
	if app.demoDone != loop || app.EmittedFrames() != 17 || len(app.frames) != 1 {
		t.Fatal("仅生成不应重置调试数据或重启演示")
	}
	if readFsmTestFile(t, root, config.FsmRobotHeader) != robot || readFsmTestFile(t, root, config.FsmUpdateSource) != update {
		t.Fatal("已有接线被重复写入")
	}
}

func TestFsmSaveConfirmsWiringAndRechecksSource(t *testing.T) {
	app, root := fsmProject(t, true)
	editorWrite(t, root, config.FsmRobotHeader, wiringRobot)
	update := strings.ReplaceAll(wiringUpdate, "\n", "\r\n")
	editorWrite(t, root, config.FsmUpdateSource, update)
	view, err := app.FsmRead("drive")
	if err != nil {
		t.Fatal(err)
	}
	list := heroFsmList(t, app)
	save := func(token string) FsmResult {
		t.Helper()
		r, err := app.FsmSave("hero", list.Mapping, "drive", view.Revision, view.Text+"\n", token)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := save("")
	preview := strings.Join(first.Warnings, "\n")
	if first.Status != "confirm" || !strings.Contains(preview, config.FsmStepCall) || !strings.Contains(preview, config.FsmMembersMacro) {
		t.Fatalf("缺少源码变更预览：%+v", first)
	}
	update += "// 外部编辑\r\n"
	editorWrite(t, root, config.FsmUpdateSource, update)
	next := save(first.Confirmation)
	if next.Status != "confirm" || next.Confirmation == first.Confirmation || readFsmTestFile(t, root, view.Path) != view.Text || readFsmTestFile(t, root, config.FsmRobotHeader) != wiringRobot {
		t.Fatalf("新源码应重新确认，确认前不得写盘：%+v", next)
	}
	if _, err := os.Stat(filepath.Join(root, "app/generated")); !os.IsNotExist(err) {
		t.Fatal("确认前生成了文件")
	}
	r := save(next.Confirmation)
	if r.Status != "saved" || r.GenerateError != "" || r.WiringError != "" {
		t.Fatalf("保存失败：%+v", r)
	}
	got := readFsmTestFile(t, root, config.FsmUpdateSource)
	if strings.Count(got, config.FsmStepCall) != 1 || !strings.HasSuffix(got, "// 外部编辑\r\n") || strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("应保留原有源码和换行：%q", got)
	}
	if problems := config.CheckFsmWiring(app.editConfig); len(problems) != 0 {
		t.Fatal(problems)
	}
}

func TestFsmBrokenWiringReportedWithoutEditingSource(t *testing.T) {
	app, root := fsmProject(t, true)
	update := strings.Replace(wiringUpdate, "// 业务逻辑写在这里。", config.FsmStepCall+"\n"+config.FsmStepCall, 1)
	editorWrite(t, root, config.FsmUpdateSource, update)
	r := saveEdits(t, app, editorSnapshot(t, app), nil, "")
	if r.WiringError == "" || readFsmTestFile(t, root, config.FsmUpdateSource) != update {
		t.Fatalf("重复接线应报告错误并保留原文：%+v", r)
	}
}

func TestFsmRepairRestoresDebugAndSkipsUnrelatedMarkdown(t *testing.T) {
	for _, missing := range []bool{false, true} {
		_, root := fsmProject(t, true)
		editorWrite(t, root, "config/fsm/README.md", "文档")
		if missing {
			if err := os.Remove(config.FsmFilePath(root, "drive")); err != nil {
				t.Fatal(err)
			}
		} else {
			editorWrite(t, root, "config/fsm/drive.md", "缺少图")
		}
		app := NewApp(false)
		if info, err := app.openProject(root); err != nil || info.DebugTarget != "" || info.LoadError == "" {
			t.Fatalf("%+v %v", info, err)
		}
		list := heroFsmList(t, app)
		if len(list.Files) != 1 || list.Files[0].Name != "drive" {
			t.Fatalf("文件列表错误：%+v", list)
		}
		names, err := app.FsmCandidates()
		if err != nil || slices.Contains(names, "README") {
			t.Fatalf("候选文件错误：%v %v", names, err)
		}
		var result FsmResult
		if missing {
			result, err = app.FsmCreate("hero", list.Mapping, "drive", list.Revision, "")
		} else {
			view, readErr := app.FsmRead("drive")
			if readErr != nil {
				t.Fatal(readErr)
			}
			result, err = app.FsmSave("hero", list.Mapping, "drive", view.Revision, fsmTemplate("drive"), "")
		}
		if err != nil || result.Status != "saved" || app.Project().DebugTarget != "hero" || app.Project().LoadError != "" {
			t.Fatalf("修复后应恢复调试：%+v %v %+v", result, err, app.Project())
		}
	}
}

func TestStudioCustomGenerationMatchesCLI(t *testing.T) {
	for _, dir := range []string{"app/other", "out/alpha"} {
		t.Run(dir, func(t *testing.T) {
			app, root := newEditor(t, strings.Replace(editorManifestText, "app/generated/", dir, 1))
			editorWrite(t, root, "config/fsm/drive.md", fsmTemplate("drive"))
			edits := []config.Edit{{Path: []string{"fsm"}, Value: []byte(`["drive"]`)}}
			for range 2 {
				r := saveEdits(t, app, editorSnapshot(t, app), edits, "")
				if r.Status != "saved" || r.WiringError != "" || r.GenerateError != "" || len(r.Warnings) > 0 {
					t.Fatalf("%+v", r)
				}
				edits = nil
				cfg, err := config.Load(root, "alpha")
				if err != nil {
					t.Fatal(err)
				}
				if err := config.CheckTargetIncludes(cfg); err != nil {
					t.Fatal(err)
				}
				if problems := config.CheckFsmWiring(cfg); len(problems) > 0 {
					t.Fatal(problems)
				}
				check, err := config.CheckGenerated(cfg)
				if err != nil || !check.Valid {
					t.Fatalf("生成检查不一致：%+v %v", check, err)
				}
			}
			if _, err := os.Stat(filepath.Join(root, "app/generated")); !os.IsNotExist(err) {
				t.Fatal("写入了其他目标目录")
			}
		})
	}
}

func TestNativeCloseWaitsForFrontendConfirmation(t *testing.T) {
	app := NewApp(false)
	if app.beforeClose(t.Context()) {
		t.Fatal("界面尚未就绪时应允许退出")
	}
	app.EnableCloseGuard()
	if !app.beforeClose(t.Context()) || !app.beforeClose(t.Context()) {
		t.Fatal("取消后再次关闭也应经过草稿确认")
	}
	app.Quit()
	if app.beforeClose(t.Context()) {
		t.Fatal("已确认退出不应再次拦截")
	}
}

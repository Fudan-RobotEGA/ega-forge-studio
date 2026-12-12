package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"egaforge/studio/internal/config"
)

const editorManifestText = `manifest_version = 1
[project]
name = "临时工程"
type = "robot"
[forge]
version = "0.9.0"
min_cli = "0.1.0"
[targets]
default = "alpha"
[targets.alpha]
variant = "competition"
config = "profiles/first.yml"
generated_dir = "app/generated/"
preset = "release"
[targets.probe]
variant = "bench"
config = "profiles/second.yml"
generated_dir = "custom/capture"
preset = "measure"
`

const editorSource = "# 自定义串口\r\nschema_version: 1\r\n\r\nhost:\r\n  baudrate: 115200 # 保留\r\n\r\ndebug:\r\n  messages:\r\n    telemetry: 0x70\r\n"

func editorWrite(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func editorRead(t *testing.T, p string) string {
	t.Helper()
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func newEditor(t *testing.T, manifest string) (*App, string) {
	t.Helper()
	root := t.TempDir()
	editorWrite(t, root, config.ManifestFileName, manifest)
	editorWrite(t, root, "profiles/first.yml", editorSource)
	editorWrite(t, root, "profiles/second.yml", "schema_version: 1\n")
	app := NewApp(false)
	if _, err := app.openProject(root); err != nil {
		t.Fatal(err)
	}
	return app, root
}

func editorSnapshot(t *testing.T, app *App) ConfigDocumentSnapshot {
	t.Helper()
	s, err := app.ConfigDocument(app.Project().EditTarget)
	if err != nil || s.Mapping == "" || s.Revision == "" || len(s.Problems) != 0 || s.ParseError != "" {
		t.Fatalf("读取编辑快照失败：%+v %v", s, err)
	}
	return s
}

func editBaud() []config.Edit {
	return []config.Edit{{Path: []string{"host", "baudrate"}, Value: []byte("460800")}}
}

func saveEdits(t *testing.T, app *App, doc ConfigDocumentSnapshot, edits []config.Edit, token string) ConfigSaveResult {
	t.Helper()
	result, err := app.SaveConfig(doc.Target, doc.Mapping, doc.Revision, edits, token)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestPreviewConfigKeepsDiskUntouched(t *testing.T) {
	app, root := newEditor(t, editorManifestText)
	doc := editorSnapshot(t, app)
	if doc.Path != filepath.Join(root, "profiles", "first.yml") || doc.Target != "alpha" {
		t.Fatalf("未使用清单中的目标或路径：%+v", doc)
	}
	preview, err := app.PreviewConfig(doc.Target, doc.Mapping, editBaud())
	if err != nil || !preview.Changed || !strings.Contains(preview.Text, "460800") || len(preview.Problems) > 0 || preview.ParseError != "" {
		t.Fatalf("预览错误：%+v %v", preview, err)
	}
	if _, err := os.Stat(filepath.Join(root, "app")); !os.IsNotExist(err) || editorRead(t, doc.Path) != editorSource {
		t.Fatal("预览不应写盘")
	}
}

func TestRegenerateWithoutChangesPreservesYamlAndChecksRevision(t *testing.T) {
	app, root := fsmProject(t, true)
	doc := editorSnapshot(t, app)
	stamp := time.Unix(1600000000, 0)
	if err := os.Chtimes(doc.Path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	result := saveEdits(t, app, doc, nil, "")
	if result.Status != "saved" || result.GenerateError != "" || result.WiringError != "" || len(result.Generated) == 0 || result.Revision != doc.Revision {
		t.Fatalf("直接生成失败：%+v", result)
	}
	if stat, err := os.Stat(doc.Path); err != nil || !stat.ModTime().Equal(stamp) || editorRead(t, doc.Path) != doc.Text {
		t.Fatal("未编辑 YAML 时不应改写文件")
	}
	if !strings.Contains(readFsmTestFile(t, root, config.FsmRobotHeader), config.FsmMembersMacro) {
		t.Fatal("已有引用也应补齐接线")
	}
	editorWrite(t, root, "configs/a.yaml", doc.Text+"# 外部修改\n")
	if got := saveEdits(t, app, doc, nil, ""); got.Status != "conflict" {
		t.Fatalf("直接生成也应检查 revision：%+v", got)
	}
}

func TestSaveConfigWritesAndRegenerates(t *testing.T) {
	app, root := newEditor(t, editorManifestText)
	doc := editorSnapshot(t, app)
	result := saveEdits(t, app, doc, editBaud(), "")
	if result.Status != "saved" || result.GenerateError != "" || result.WiringError != "" || result.ReloadError != "" ||
		len(result.Generated) == 0 || result.Revision == doc.Revision || result.Revision == "" {
		t.Fatalf("保存和生成失败：%+v", result)
	}
	if got := editorRead(t, doc.Path); got != strings.Replace(editorSource, "115200", "460800", 1) {
		t.Fatalf("意外改写了注释、十六进制、键顺序或换行：%q", got)
	}
	if app.Project().ConfiguredBaudrate != 460800 {
		t.Fatal("调试会话配置未刷新")
	}
	if _, err := os.Stat(filepath.Join(root, "custom")); !os.IsNotExist(err) {
		t.Fatal("不应生成其他目标")
	}
}

func TestSaveConfigDetectsExternalChange(t *testing.T) {
	app, root := newEditor(t, editorManifestText)
	doc := editorSnapshot(t, app)
	external := editorSource + "# 外部编辑\r\n"
	editorWrite(t, root, "profiles/first.yml", external)
	for _, revision := range []string{doc.Revision, ""} {
		doc.Revision = revision
		result := saveEdits(t, app, doc, editBaud(), "")
		if result.Status != "conflict" || result.Text == "" || editorRead(t, doc.Path) != external {
			t.Fatalf("版本冲突处理错误：%+v", result)
		}
	}
	// 覆盖保存也必须重新取得磁盘版本。
	result := saveEdits(t, app, editorSnapshot(t, app), editBaud(), "")
	if result.Status != "saved" || !strings.Contains(editorRead(t, doc.Path), "# 外部编辑") {
		t.Fatalf("覆盖保存失败：%+v", result)
	}
}

func TestSaveConfigRejectsChangedMapping(t *testing.T) {
	for _, pair := range [][2]string{{"profiles/first.yml", "profiles/second.yml"}, {"competition", "bench"}, {"app/generated/", "out/"}} {
		app, root := newEditor(t, editorManifestText)
		doc := editorSnapshot(t, app)
		editorWrite(t, root, "profiles/second.yml", editorSource) // 内容相同，单靠 revision 发现不了映射切换。
		editorWrite(t, root, config.ManifestFileName, strings.Replace(editorManifestText, pair[0], pair[1], 1))
		if _, err := app.PreviewConfig(doc.Target, doc.Mapping, editBaud()); err == nil {
			t.Errorf("清单 %s 变更应使预览失效", pair[0])
		}
		if _, err := app.SaveConfig(doc.Target, doc.Mapping, doc.Revision, editBaud(), ""); err == nil {
			t.Errorf("清单 %s 变更应使保存失效", pair[0])
		}
		if _, err := app.Reload(); err != nil {
			t.Fatal(err)
		}
		if result := saveEdits(t, app, doc, editBaud(), ""); result.Status != "invalid" {
			t.Fatalf("重载后接受了旧快照：%+v", result)
		}
		if editorRead(t, doc.Path) != editorSource || editorRead(t, filepath.Join(root, "profiles", "second.yml")) != editorSource {
			t.Fatal("旧快照不应改写任何文件")
		}
	}
}

func TestSaveConfigBenchUsesCustomOutput(t *testing.T) {
	app, root := newEditor(t, editorManifestText)
	if _, err := app.SetEditTarget("probe"); err != nil {
		t.Fatal(err)
	}
	doc := editorSnapshot(t, app)
	editorWrite(t, root, "config/fsm/drive.md", fsmTemplate("drive"))
	rejected := saveEdits(t, app, doc, []config.Edit{{Path: []string{"fsm"}, Value: []byte(`["drive"]`)}}, "")
	if rejected.Status != "invalid" || len(rejected.Problems) == 0 {
		t.Fatalf("Bench 目标不应引用 FSM：%+v", rejected)
	}
	result := saveEdits(t, app, doc, []config.Edit{{Path: []string{"host"}, Value: []byte(`{"baudrate":921600}`)}}, "")
	if result.Status != "saved" || result.GenerateError != "" || len(result.Generated) != 3 {
		t.Fatalf("Bench 生成失败：%+v", result)
	}
	for _, file := range result.Generated {
		if filepath.Dir(file) != filepath.Join(root, "custom", "capture") {
			t.Fatalf("输出路径错误：%s", file)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "app")); !os.IsNotExist(err) || app.Project().ConfiguredBaudrate != 115200 {
		t.Fatal("保存 Bench 目标不应生成竞赛脚手架或切换调试目标")
	}
}

func TestVariantFieldsAcrossPreviewAndSave(t *testing.T) {
	manifest := strings.NewReplacer("alpha", "car-01", "probe", "rig-02").Replace(editorManifestText)
	app, root := newEditor(t, manifest)
	const hidden = "schema_version: 1\n# Bench 不编辑此分区\ndebug:    { port: uart1, messages: {telemetry: 0x70} }   # 原样保留\n"
	editorWrite(t, root, "profiles/second.yml", hidden)
	for _, tc := range []struct {
		target, key, invalid, valid string
	}{
		{"car-01", "safety", `{"master_enable":"true","recovery":{"max_offline_ms":0,"drain_cycles":65535}}`,
			`{"master_enable":true,"recovery":{"max_offline_ms":600000,"drain_cycles":65534}}`},
		{"car-01", "variables", `{"logging":{"id":1,"type":"bool","access":"read_write","min":0,"max":1}}`,
			`{"logging":{"id":1,"type":"bool","access":"read_write"}}`},
		{"rig-02", "daq", `{"port":"uart1","block_bytes":237,"default_rate_hz":4000,"max_rate_hz":2000}`,
			`{"port":"usb","block_bytes":236,"default_rate_hz":2000,"max_rate_hz":4000}`},
	} {
		t.Run(tc.key, func(t *testing.T) {
			if _, err := app.SetEditTarget(tc.target); err != nil {
				t.Fatal(err)
			}
			doc := editorSnapshot(t, app)
			raw := editorRead(t, doc.Path)
			edits := []config.Edit{{Path: []string{tc.key}, Value: []byte(tc.invalid)}}
			preview, err := app.PreviewConfig(doc.Target, doc.Mapping, edits)
			rejected := saveEdits(t, app, doc, edits, "")
			if err != nil || len(preview.Problems) == 0 || !strings.HasPrefix(preview.Problems[0].Path, tc.key) ||
				len(preview.Problems) != len(rejected.Problems) || rejected.Status != "invalid" || editorRead(t, doc.Path) != raw {
				t.Fatalf("预览和保存应同时拒绝非法值并保留原文：%+v %+v %v", preview, rejected, err)
			}
			edits[0].Value = []byte(tc.valid)
			saved := saveEdits(t, app, doc, edits, "")
			if saved.Status != "saved" || saved.GenerateError != "" || !strings.Contains(saved.Text, tc.key+":") {
				t.Fatalf("保存合法值失败：%+v", saved)
			}
			if tc.key == "daq" && !strings.HasPrefix(saved.Text, hidden) {
				t.Fatalf("重排了隐藏分区：%q", saved.Text)
			}
		})
	}
	for file, guard := range map[string]string{
		"app/generated/debug_config.hpp": "DEBUG_CONFIG_CAR_01_HPP",
		"custom/capture/daq_config.hpp":  "DAQ_CONFIG_RIG_02_HPP",
	} {
		if !strings.Contains(editorRead(t, filepath.Join(root, file)), guard) {
			t.Errorf("%s 的宏名没有处理目标名中的连字符", file)
		}
	}
}

func TestUnsupportedTestsSectionIsReportedAndPreserved(t *testing.T) {
	app, root := newEditor(t, editorManifestText)
	source := editorSource + "tests: {legacy: true}\r\n"
	editorWrite(t, root, "profiles/first.yml", source)
	doc, err := app.ConfigDocument("alpha")
	if err != nil || len(doc.Problems) != 1 || doc.Problems[0].Path != "tests" {
		t.Fatalf("未提示遗留 tests 字段：%+v %v", doc, err)
	}
	result := saveEdits(t, app, doc, editBaud(), "")
	if result.Status != "invalid" || editorRead(t, doc.Path) != source {
		t.Fatalf("不应静默迁移 tests：%+v", result)
	}
}

func TestSaveConfigConfirmsSharedDirectoryAndCleanup(t *testing.T) {
	source := strings.NewReplacer("custom/capture", "app/generated", `"bench"`, `"competition"`).Replace(editorManifestText)
	app, root := newEditor(t, source)
	doc := editorSnapshot(t, app)
	first := saveEdits(t, app, doc, editBaud(), "")
	if first.Status != "confirm" || first.Confirmation == "" || !strings.Contains(strings.Join(first.Warnings, ""), "probe") {
		t.Fatalf("未提示共用目录：%+v", first)
	}
	editorWrite(t, root, "app/generated/archive.txt", "记录")
	second := saveEdits(t, app, doc, editBaud(), first.Confirmation)
	if second.Status != "confirm" || !strings.Contains(strings.Join(second.Warnings, ""), "app/generated/archive.txt") ||
		second.Confirmation == first.Confirmation || editorRead(t, doc.Path) != editorSource {
		t.Fatalf("增加待删除文件后应重新确认：%+v", second)
	}
	if editorRead(t, filepath.Join(root, "app/generated/archive.txt")) != "记录" {
		t.Fatal("确认前不应删除文件")
	}
	saved := saveEdits(t, app, doc, editBaud(), second.Confirmation)
	if saved.Status != "saved" || len(saved.Removed) != 1 || filepath.Base(saved.Removed[0]) != "archive.txt" {
		t.Fatalf("确认后未正确生成：%+v", saved)
	}
}

func TestSaveConfigBlocksUnsafeOutput(t *testing.T) {
	for _, dir := range []string{"app/", "profiles/", "config/fsm/", ".git/objects/", "src/"} {
		app, root := newEditor(t, strings.Replace(editorManifestText, "app/generated/", dir, 1))
		editorWrite(t, root, "src/main.cpp", "// 手写程序")
		doc := editorSnapshot(t, app)
		got := saveEdits(t, app, doc, editBaud(), "强制")
		if got.Status != "invalid" || len(got.Problems) == 0 || editorRead(t, doc.Path) != editorSource {
			t.Fatalf("危险目录 %s 应阻止保存：%+v", dir, got)
		}
	}
}

func TestSaveConfigReportsGenerationFailureAfterWriting(t *testing.T) {
	app, root := newEditor(t, editorManifestText)
	doc := editorSnapshot(t, app)
	// 用同名子目录稳定地制造写文件失败，避免依赖系统权限。
	if err := os.MkdirAll(filepath.Join(root, "app/generated/can_config.hpp"), 0o755); err != nil {
		t.Fatal(err)
	}
	got := saveEdits(t, app, doc, editBaud(), "")
	if got.Status != "saved" || got.GenerateError == "" || got.WiringError != "" || got.Revision == doc.Revision ||
		!strings.Contains(editorRead(t, doc.Path), "460800") || app.Project().ConfiguredBaudrate != 460800 {
		t.Fatalf("未准确报告 YAML 已保存、生成失败：%+v", got)
	}
}

func TestSaveConfigProtectsFsmReferencesAndCleansUnusedHeaders(t *testing.T) {
	app, root := fsmProject(t, true)
	doc := editorSnapshot(t, app)
	cfg, err := config.Load(root, doc.Target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.Generate(cfg, true); err != nil {
		t.Fatal(err)
	}
	editorWrite(t, root, "app/custom.cpp", "#include \"generated/fsm_drive_generated.hpp\"\n")
	edits := []config.Edit{{Path: []string{"fsm"}, Value: []byte("[]")}}
	blocked := saveEdits(t, app, doc, edits, "")
	if blocked.Status != "invalid" || len(blocked.Problems) != 1 || !strings.Contains(blocked.Problems[0].Message, "app/custom.cpp") {
		t.Fatalf("未拦截用户源码中的引用：%+v", blocked)
	}
	editorWrite(t, root, "app/custom.cpp", "// 已移除引用")
	pending := saveEdits(t, app, doc, edits, "")
	if pending.Status != "confirm" {
		t.Fatalf("清理前未要求确认：%+v", pending)
	}
	saved := saveEdits(t, app, doc, edits, pending.Confirmation)
	if saved.Status != "saved" || saved.WiringError != "" || len(saved.Removed) != 1 ||
		filepath.Base(saved.Removed[0]) != "fsm_drive_generated.hpp" {
		t.Fatalf("未清理取消引用的头文件：%+v", saved)
	}
}

func TestSaveConfigCustomDirectoryDoesNotWriteDefaultIncludes(t *testing.T) {
	app, root := newEditor(t, strings.Replace(editorManifestText, "app/generated/", "custom/alpha", 1))
	doc := editorSnapshot(t, app)
	editorWrite(t, root, "config/fsm/drive.md", fsmTemplate("drive"))
	editorWrite(t, root, "app/current.cpp", "#include \"generated/can_config.hpp\"\n")
	result := saveEdits(t, app, doc, []config.Edit{{Path: []string{"fsm"}, Value: []byte(`["drive"]`)}}, "")
	warnings := strings.Join(result.Warnings, "\n")
	if result.Status != "saved" || result.GenerateError != "" || !strings.Contains(result.WiringError, "app/robot.hpp") ||
		!strings.Contains(warnings, "app/current.cpp") || !strings.Contains(warnings, "app/pipeline/init.cpp") {
		t.Fatalf("未明确报告接线和脚手架问题：%+v", result)
	}
	if _, err := os.Stat(filepath.Join(root, "app", "robot.hpp")); !os.IsNotExist(err) {
		t.Fatal("自定义生成目录下不应写入引用旧路径的脚手架")
	}
	if _, err := os.Stat(filepath.Join(root, "custom/alpha/fsm_drive_generated.hpp")); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".hpp", ".cpp"} {
		if _, err := os.Stat(filepath.Join(root, "app/fsm/drive_actions"+ext)); err != nil {
			t.Fatalf("自定义生成目录也需要补齐独立动作骨架：%v", err)
		}
	}
}

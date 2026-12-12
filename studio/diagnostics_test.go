package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/doctor"
	"egaforge/studio/internal/update"
)

func requireDiagnostic(t *testing.T, d DiagnosticReport, id, target string, status doctor.Status) {
	t.Helper()
	for _, c := range d.Checks {
		if c.ID == id && c.Target == target && c.Status == status {
			return
		}
	}
	t.Fatalf("缺少检查 %s %s %s：%+v", id, target, status, d.Checks)
}

func TestDiagnoseWithoutProjectAndCLI(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	app := NewApp(false)
	d, err := app.Diagnose(false)
	if err != nil || d.Root != "" || d.CLIVersion != "" || d.StudioVersion != Version || len(d.Hints) == 0 || d.CheckedAt == 0 {
		t.Fatalf("%+v %v", d, err)
	}
	requireDiagnostic(t, d, "cli.path", "", doctor.Error)
	requireDiagnostic(t, d, "tool.cmake", "", doctor.Error)
	requireDiagnostic(t, d, "tool.git", "", doctor.Warn)
}

func TestDiagnoseAllTargetsReadOnly(t *testing.T) {
	app, root := newEditor(t, editorManifestText)
	cli := doctor.Check{ID: "cli.path", Group: "environment", Status: doctor.OK, Path: "ega"}
	d := inspectLocal(root, cli, "0.0.9", doctor.ToolchainReport{})
	if !slices.Equal(d.Targets, []string{"alpha", "probe"}) || d.Upstream != config.DefaultUpstream || d.ForgeVersion != "0.9.0" || d.CLIVersion != "0.0.9" {
		t.Fatal(d)
	}
	requireDiagnostic(t, d, "manifest.cli_too_old", "", doctor.Error)
	for _, target := range d.Targets {
		requireDiagnostic(t, d, "config.valid", target, doctor.OK)
	}
	requireDiagnostic(t, d, "generated.missing", "alpha", doctor.Warn)
	requireDiagnostic(t, d, "generated.skipped", "probe", doctor.Skip)
	if _, err := os.Stat(filepath.Join(root, "app")); !os.IsNotExist(err) {
		t.Fatal("只读检查生成了文件")
	}
	if readFsmTestFile(t, root, config.ManifestFileName) != editorManifestText || app.Project().DebugTarget != "alpha" {
		t.Fatal("诊断改变了清单或调试目标")
	}
	d = inspectLocal(root, cli, "", doctor.ToolchainReport{})
	requireDiagnostic(t, d, "manifest.cli_unknown", "", doctor.Skip)
}

func TestDiagnoseFailedOpenPreservesSession(t *testing.T) {
	app, root := newEditor(t, editorManifestText)
	t.Setenv("PATH", t.TempDir())
	other := t.TempDir()
	before := editorSnapshot(t, app)
	for _, id := range []string{"manifest.missing", "project.legacy", "manifest.invalid"} {
		switch id {
		case "project.legacy":
			for _, f := range []string{"_ega/bsp/dwt.hpp", "CMakeLists.txt", "config/targets/robot.yaml"} {
				editorWrite(t, other, f, "")
			}
			editorWrite(t, other, "VERSION", "0.4.2\n")
		case "manifest.invalid":
			editorWrite(t, other, config.ManifestFileName, "[broken")
		}
		if _, err := app.openProject(other); err == nil {
			t.Fatal("打开损坏的工程应失败")
		}
		d, err := app.Diagnose(true)
		if err != nil || d.Root != other || app.Project().Root != root || editorSnapshot(t, app).Mapping != before.Mapping {
			t.Fatalf("%+v %v", d, err)
		}
		requireDiagnostic(t, d, id, "", doctor.Error)
	}
	if _, err := app.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Diagnose(true); err == nil {
		t.Fatal("重载成功后应清除旧的失败目录")
	}
}

func TestVersionCacheSelectsManifestUpstream(t *testing.T) {
	const url = "https://example.org/team/forge"
	manifest := strings.Replace(editorManifestText, "[forge]", "[forge]\nupstream = \""+url+"\"", 1)
	app, root := newEditor(t, manifest)
	home := t.TempDir()
	t.Setenv("EGA_HOME", home)
	t.Setenv("EGA_NO_UPDATE_CHECK", "1")
	file, _ := update.CacheFile(home)
	old := time.Now().Add(-48 * time.Hour).UnixMilli()
	update.Write(file, update.State{CLI: update.Entry{CheckedAt: old, Latest: "v0.6.3"}, Forge: map[string]update.Entry{url: {CheckedAt: old, Latest: "v0.9.1"}, config.DefaultUpstream: {Latest: "v9.9.9"}}})
	r, err := app.CheckVersions(false, false)
	if err != nil || !r.Disabled || r.Root != root || r.Tools.Latest != "v0.6.3" || r.Forge.Latest != "v0.9.1" || r.Upstream != url {
		t.Fatalf("%+v %v", r, err)
	}
	for _, raw := range []string{"https://user:pass@example.org/team", "https://example.org/repo?token=secret", "file:///tmp/repo", "git@example.org:team/forge"} {
		if v, ok := publicUpstream(raw); ok || v != "" {
			t.Fatal("不应自动使用此上游")
		}
	}
}

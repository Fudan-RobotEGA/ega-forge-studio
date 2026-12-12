package commands

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"egaforge/studio/internal/cli/utils"
)

func TestFindStudio(t *testing.T) {
	const asset = "ega-studio-windows-amd64.exe"
	home, cli, project := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("EGA_HOME", home)
	t.Chdir(project)
	// 工程中的同名文件不应被执行。
	writeTestFile(t, project, "ega-studio.exe", "")
	if _, err := findStudio(cli, asset); err == nil || !strings.Contains(err.Error(), "ega update --studio") {
		t.Fatalf("未安装时应提示安装命令，得到 %v", err)
	}
	for _, tc := range []struct{ dir, name string }{
		{home, "studio/ega-studio.exe"},
		{cli, "ega-studio.exe"},
		{cli, asset},
	} {
		writeTestFile(t, tc.dir, tc.name, "")
		got, err := findStudio(cli, asset)
		if err != nil || got != filepath.Join(tc.dir, tc.name) {
			t.Fatalf("查找 %s：%q, %v", tc.name, got, err)
		}
	}
}

func TestStudioProcessUsesCallerDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ega-studio.exe")
	cwd := filepath.Join(t.TempDir(), "工程 甲", "app")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	cmd, err := studioProcess(path, &utils.Options{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != cwd || !slices.Equal(cmd.Args, []string{path}) {
		t.Fatalf("默认应保留当前目录并由 Studio 查找工程：%q %v", cmd.Dir, cmd.Args)
	}
	settings := &utils.Options{Root: "../其他 工程", SkipUpdateCheck: true}
	cmd, err = studioProcess(path, settings, true)
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != cwd || !slices.Equal(cmd.Args, []string{path, "--root", settings.Root, "--demo"}) || !slices.Contains(cmd.Environ(), "EGA_NO_UPDATE_CHECK=1") {
		t.Fatalf("显式参数应原样传递并保留工作目录：%q %v", cmd.Dir, cmd.Args)
	}
}

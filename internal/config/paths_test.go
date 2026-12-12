package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckProjectPathRejectsTraversalAndMetadata(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"", ".", "../other", filepath.Join(root, "absolute"), ".git/objects", "nested/.Git/refs"} {
		if err := CheckProjectPath(root, rel); err == nil {
			t.Errorf("不应接受路径 %q", rel)
		}
	}
	if err := CheckProjectPath(root, "out/not-created"); err != nil {
		t.Fatalf("应允许尚未生成的目录：%v", err)
	}
}

func TestCheckProjectPathRejectsLinkedEntries(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "app")); err != nil {
		t.Skipf("无法创建目录符号链接：%v", err)
	}
	if err := CheckScaffoldPaths(&Config{Root: root}); err == nil {
		t.Fatal("脚手架不能沿目录链接写入应用代码")
	}
	if err := os.WriteFile(filepath.Join(outside, "config.yaml"), []byte("schema_version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CheckConfigFile(root, "app/config.yaml"); err == nil {
		t.Fatal("配置文件不能沿目录链接读取")
	}
	if err := os.Mkdir(filepath.Join(root, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "config.yaml"), filepath.Join(root, "out", "can_config.hpp")); err != nil {
		t.Skipf("无法创建文件符号链接：%v", err)
	}
	if err := CheckGeneratedDir(&Manifest{Root: root}, TargetManifest{GeneratedDir: "out"}); err == nil {
		t.Fatal("不应允许写入生成目录内的符号链接")
	}
}

func TestStaleGeneratedFilesIncludesPendingFsm(t *testing.T) {
	root := t.TempDir()
	cfg, err := Parse(root, "a.yaml", "custom", []byte("schema_version: 1\nfsm: [drive]\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.GeneratedDir = filepath.Join(root, "out")
	if err := os.Mkdir(cfg.GeneratedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fsm_drive_generated.hpp", "stale.txt"} {
		if err := os.WriteFile(filepath.Join(cfg.GeneratedDir, name), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stale, err := StaleGeneratedFiles(cfg)
	if err != nil || len(stale) != 1 || filepath.Base(stale[0]) != "stale.txt" {
		t.Fatalf("新建或修复状态机时不应误报清理：%v %v", stale, err)
	}
	if _, err := os.Stat(stale[0]); err != nil {
		t.Fatal("预览清理范围不应删除文件")
	}
}

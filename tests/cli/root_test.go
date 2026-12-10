package main

import (
	"bytes"
	"strings"
	"testing"

	"egaforge/studio/src/cli/utils"
	"egaforge/studio/src/core/daq"
)

func TestRootCommandRegistration(t *testing.T) {
	root := newRootCommand(&utils.Options{})
	for _, path := range [][]string{
		{"version"}, {"sync"}, {"config"}, {"generated"}, {"device"},
		{"debug"}, {"var"}, {"bench"}, {"firmware"}, {"doctor"},
		{"device", "ports"}, {"debug", "monitor"}, {"debug", "send"}, {"debug", "record"},
		{"bench", "run"}, {"bench", "report"}, {"firmware", "deploy"},
	} {
		command, remaining, err := root.Find(path)
		if err != nil || len(remaining) != 0 || command.Name() != path[len(path)-1] {
			t.Errorf("命令 %v 注册异常：command=%v remaining=%v err=%v", path, command, remaining, err)
		}
	}
}

func TestSyncCommandHelp(t *testing.T) {
	root := newRootCommand(&utils.Options{})
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	root.SetArgs([]string{"sync", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	help := output.String()
	for _, text := range []string{
		"ega sync [version]", "将 Forge 官方稳定版本合并到当前分支",
		"ega sync v0.2.0", "ega sync --continue", "ega sync --abort", "--yes",
	} {
		if !strings.Contains(help, text) {
			t.Errorf("sync 帮助缺少 %q：\n%s", text, help)
		}
	}
	if strings.Contains(help, "ega update") {
		t.Fatalf("sync 帮助残留旧命令：\n%s", help)
	}
}

func TestRootCommandRejectsOldUpdateName(t *testing.T) {
	root := newRootCommand(&utils.Options{})
	if _, _, err := root.Find([]string{"update"}); err == nil {
		t.Fatal("旧 update 命令仍被注册")
	}
}

func TestRootGlobalOptionsAndVersion(t *testing.T) {
	previousVersion, previousTool := Version, daq.ToolVersion
	t.Cleanup(func() { Version, daq.ToolVersion = previousVersion, previousTool })
	Version = "0.0.0-layout-test"
	settings := &utils.Options{}
	root := newRootCommand(settings)
	if daq.ToolVersion != Version {
		t.Fatalf("Bench 元数据版本 = %q，期望 %q", daq.ToolVersion, Version)
	}
	project := t.TempDir()
	if err := root.ParseFlags([]string{"--root", project, "--target", "test", "--format", "json", "--no-update-check"}); err != nil {
		t.Fatal(err)
	}
	want := utils.Options{Root: project, Target: "test", Format: "json", SkipUpdateCheck: true}
	if *settings != want {
		t.Fatalf("全局选项 = %+v，期望 %+v", *settings, want)
	}
}

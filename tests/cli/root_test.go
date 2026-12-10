package main

import (
	"testing"

	"egaforge/studio/src/cli/utils"
	"egaforge/studio/src/core/daq"
)

func TestRootCommandRegistration(t *testing.T) {
	root := newRootCommand(&utils.Options{})
	for _, path := range [][]string{
		{"version"}, {"update"}, {"config"}, {"generated"}, {"device"},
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

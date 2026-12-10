package cli

import (
	"os"
	"path/filepath"
	"testing"

	"egaforge/studio/internal/cli/utils"
)

// 完整走 CLI 的加载、校验、生成、脚手架与一致性检查，读写仅限临时副本。
func TestConfigCommandsUseStandaloneFixture(t *testing.T) {
	root := t.TempDir()
	fixture := filepath.Join("..", "..", "testdata", "project")
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatalf("复制测试工程失败: %v", err)
	}
	commands := [][]string{
		{"config", "generate", "--all"},
		{"config", "check", "robot"},
		{"config", "check", "test"},
		{"generated", "check", "--all"},
	}
	for _, arguments := range commands {
		command := newRootCommand(&utils.Options{}, testVersion)
		command.SetArgs(append([]string{"--root", root, "--no-update-check"}, arguments...))
		if err := command.Execute(); err != nil {
			t.Fatalf("%v: %v", arguments, err)
		}
	}
	for _, relative := range []string{
		"app/main.cpp",
		"app/fsm/chassis_actions.hpp",
		"app/fsm/gimbal_actions.hpp",
		"app/generated/fsm_robots_generated.hpp",
		"bench/generated/daq_config.hpp",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(relative))); err != nil {
			t.Errorf("缺少生成文件 %s: %v", relative, err)
		}
	}
}

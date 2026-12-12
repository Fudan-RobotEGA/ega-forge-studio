package doctor

import (
	"slices"
	"testing"

	"egaforge/studio/internal/config"
)

func TestWorktreeCountsOnlyProjectFiles(t *testing.T) {
	raw := "## dev...origin/dev [ahead 2]\x00 M other/a\x00?? robot/managed/中文 图.hpp\x00M  robot/managed/local/file.hpp\x00 D robot/app/user.hpp\x00"
	git := parseWorktree("robot/", raw, config.SyncManifest{Managed: []string{"managed/"}, Exclude: []string{"managed/local/"}})
	if git == nil || git.Branch != "dev" || git.Changed != 3 || !slices.Equal(git.Managed, []string{"managed/中文 图.hpp"}) {
		t.Fatalf("%+v", git)
	}
	if parseWorktree("", "", config.SyncManifest{}) != nil {
		t.Fatal("缺少 Git 结果时应显示状态不可用")
	}
}

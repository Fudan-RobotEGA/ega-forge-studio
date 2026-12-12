package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cleanupConfig(t *testing.T) *Config {
	t.Helper()
	root := t.TempDir()
	cfg, err := Parse(root, filepath.Join(root, "target.yaml"), "custom", []byte("schema_version: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.GeneratedDir = filepath.Join(root, "out")
	if err := os.Mkdir(cfg.GeneratedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestGenerateWithCleanupRequiresFullApproval(t *testing.T) {
	cfg := cleanupConfig(t)
	first := filepath.Join(cfg.GeneratedDir, "a.txt")
	later := filepath.Join(cfg.GeneratedDir, "b.txt")
	if err := os.WriteFile(first, []byte("已确认"), 0o644); err != nil {
		t.Fatal(err)
	}
	approved, err := StaleGeneratedFiles(cfg)
	if err != nil || len(approved) != 1 || approved[0] != first {
		t.Fatalf("首次确认范围错误：%v %v", approved, err)
	}
	if err := os.WriteFile(later, []byte("确认后新建"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, scope := range [][]string{nil, approved} {
		if _, err := GenerateWithCleanup(cfg, false, scope); err == nil || !strings.Contains(err.Error(), "清理范围已变化") {
			t.Fatalf("清理范围扩大应停止删除：%v", err)
		}
		for _, file := range []string{first, later} {
			if _, err := os.Stat(file); err != nil {
				t.Fatalf("确认范围不足时不应删除 %s：%v", file, err)
			}
		}
	}
	result, err := GenerateWithCleanup(cfg, false, []string{first, later})
	if err != nil || len(result.Removed) != 2 {
		t.Fatalf("重新确认后清理失败：%+v %v", result, err)
	}
}

func TestGenerateKeepsCaseInsensitiveOutput(t *testing.T) {
	cfg := cleanupConfig(t)
	upper := filepath.Join(cfg.GeneratedDir, "CAN_CONFIG.HPP")
	lower := filepath.Join(cfg.GeneratedDir, "can_config.hpp")
	if err := os.WriteFile(upper, []byte("旧文件"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 以实际卷的大小写规则为准，同一操作系统可以挂载不同类型的文件系统。
	_, lookupErr := os.Stat(lower)
	stale, err := StaleGeneratedFiles(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if lookupErr == nil && len(stale) != 0 {
		t.Fatalf("不能把同一文件视作清理对象：%v", stale)
	}
	if os.IsNotExist(lookupErr) && (len(stale) != 1 || stale[0] != upper) {
		t.Fatalf("区分大小写的文件系统应保留原有清理语义：%v", stale)
	}
	if _, err := GenerateWithCleanup(cfg, false, stale); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(lower); err != nil || string(data) != RenderCanConfig(cfg) {
		t.Fatalf("生成后头文件丢失或内容错误：%v", err)
	}
}

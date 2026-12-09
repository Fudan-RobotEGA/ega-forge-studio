package config

import (
	"os"
	"path/filepath"
	"testing"
)

// 生成目录里不该有配置不再要求的文件：手改 YAML 删掉引用之后，上一版的头文件
// 会留在磁盘上并照旧进固件编译。

// copyFsmDirectory 把仓库里的 config/fsm 复制到临时根，否则状态机校验过不去。
func copyFsmDirectory(t *testing.T, root string) {
	t.Helper()
	source := filepath.Join(fixtureRoot(t), "config", "fsm")
	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", source, err)
	}
	target := filepath.Join(root, "config", "fsm")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(source, entry.Name()))
		if readErr != nil {
			t.Fatalf("读取 %s 失败: %v", entry.Name(), readErr)
		}
		if writeErr := os.WriteFile(filepath.Join(target, entry.Name()), data, 0o644); writeErr != nil {
			t.Fatalf("写入 %s 失败: %v", entry.Name(), writeErr)
		}
	}
}

// staleStatuses 返回结果里状态不是 ok 的条目。
func staleStatuses(result GeneratedCheckResult) map[string]string {
	statuses := map[string]string{}
	for _, file := range result.Files {
		if file.Status != "ok" {
			statuses[file.Path] = file.Status
		}
	}
	return statuses
}

func TestCheckGeneratedReportsStaleFiles(t *testing.T) {
	root := t.TempDir()
	copyFsmDirectory(t, root)

	loaded, err := Parse(root, "robot.yaml", "robot", []byte(robotSource(t)))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if _, err := Generate(loaded, false); err != nil {
		t.Fatalf("生成失败: %v", err)
	}

	// 生成完目录与配置一致，不该报出任何差异。
	result, err := CheckGenerated(loaded)
	if err != nil {
		t.Fatalf("检查失败: %v", err)
	}
	if statuses := staleStatuses(result); len(statuses) != 0 {
		t.Fatalf("刚生成完就不该有差异: %v", statuses)
	}

	// 塞一个配置不再要求的文件进去。
	stale := filepath.Join(GeneratedDir(loaded), "fsm_gone_generated.hpp")
	if err := os.WriteFile(stale, []byte("// 上一次留下的\n"), 0o644); err != nil {
		t.Fatalf("写入残留文件失败: %v", err)
	}

	result, err = CheckGenerated(loaded)
	if err != nil {
		t.Fatalf("检查失败: %v", err)
	}
	if result.Valid {
		t.Error("有残留文件时不该判定为一致")
	}
	statuses := staleStatuses(result)
	if len(statuses) != 1 {
		t.Fatalf("应当只报出残留文件: %v", statuses)
	}
	if statuses[stale] != "stale" {
		t.Errorf("状态不对: %q", statuses[stale])
	}

	// 再生成一次：生成目录是配置的投影，残留文件应当被清掉。
	generated, err := Generate(loaded, false)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if len(generated.Removed) != 1 || generated.Removed[0] != stale {
		t.Errorf("应当清理残留文件: %v", generated.Removed)
	}
	if _, statErr := os.Stat(stale); statErr == nil {
		t.Error("残留文件应当被删掉")
	}
	result, err = CheckGenerated(loaded)
	if err != nil {
		t.Fatalf("检查失败: %v", err)
	}
	if statuses := staleStatuses(result); len(statuses) != 0 {
		t.Errorf("清理之后不该再有差异: %v", statuses)
	}
}

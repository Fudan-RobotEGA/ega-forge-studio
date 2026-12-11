package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/bench"
	"egaforge/studio/internal/config"
)

func TestScenarioPathUsesManagedDir(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{Root: root, Target: "bench", Variant: config.VariantBench}

	managedDir := filepath.Join(root, filepath.FromSlash(bench.ScenarioDirName))
	if err := os.MkdirAll(managedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	managedFile := filepath.Join(managedDir, "imu-01.yaml")
	if err := os.WriteFile(managedFile, []byte("name: imu-01\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := scenarioPath(cfg, "imu-01")
	if err != nil {
		t.Fatalf("查找场景失败: %v", err)
	}
	if got != managedFile {
		t.Fatalf("scenarioPath = %q，期望 %q", got, managedFile)
	}

	if _, err := scenarioPath(cfg, "missing"); err == nil ||
		!strings.Contains(err.Error(), filepath.FromSlash(bench.ScenarioDirName)) {
		t.Fatalf("期望包含 _bench/scenarios 路径提示，实际: %v", err)
	}
}

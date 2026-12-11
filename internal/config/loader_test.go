package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindProjectRootUsesManifestFile(t *testing.T) {
	root := filepath.Clean(t.TempDir())
	if err := os.WriteFile(ManifestPath(root), []byte(validManifestSample), 0o644); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(root, "app", "pipeline")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	// 子目录里仅有 CMakeLists.txt 时，不应误判为项目根目录。
	if err := os.WriteFile(filepath.Join(root, "app", "CMakeLists.txt"), []byte("# sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := FindProjectRoot(nested)
	if err != nil {
		t.Fatalf("FindProjectRoot(%s) 失败: %v", nested, err)
	}
	if got != root {
		t.Fatalf("FindProjectRoot = %q，期望 %q", got, root)
	}

	// 传入文件路径时也应向上定位到项目根目录。
	filePath := filepath.Join(root, "app", "CMakeLists.txt")
	gotFromFile, err := FindProjectRoot(filePath)
	if err != nil {
		t.Fatalf("FindProjectRoot(%s) 失败: %v", filePath, err)
	}
	if gotFromFile != root {
		t.Fatalf("FindProjectRoot(file) = %q，期望 %q", gotFromFile, root)
	}
}

func TestFindProjectRootRequiresManifest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "CMakeLists.txt"), []byte("# plain cmake\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "config", "targets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if IsProjectRoot(dir) {
		t.Fatalf("缺少 egaproject.toml 的目录不应被识别为项目根目录: %s", dir)
	}
	if _, err := FindProjectRoot(dir); err == nil {
		t.Fatal("缺少 egaproject.toml 的目录应返回错误")
	}

	// 同名目录不应被误判为清单文件。
	if err := os.MkdirAll(ManifestPath(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if IsProjectRoot(dir) {
		t.Fatalf("egaproject.toml 为目录时不应被识别为项目根目录: %s", dir)
	}
}

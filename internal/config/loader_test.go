package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindProjectRootSkipsNestedCMakeLists(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "CMakeLists.txt"), []byte("cmake_minimum_required(VERSION 3.22)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "config", "targets"), 0o755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(root, "app", "pipeline")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	// 子目录里也有 CMakeLists.txt 时，不应把子目录误判为项目根目录。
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

func TestFindProjectRootRequiresTargetsDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "CMakeLists.txt"), []byte("# plain cmake\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsProjectRoot(dir) {
		t.Fatalf("缺少 config/targets 的目录不应被识别为项目根目录: %s", dir)
	}
	if _, err := FindProjectRoot(dir); err == nil {
		t.Fatal("仅有 CMakeLists.txt 的普通目录应返回错误")
	}
}

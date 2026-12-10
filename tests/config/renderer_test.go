package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 逐字节比对：生成器输出必须与基线完全一致。
// 设置 EGA_GOLDEN_WRITE=1 时改为写入基线，用于有意修改生成器或配置后重建快照。
func TestGeneratedFilesMatchGolden(t *testing.T) {
	root := fixtureRoot(t)
	goldenRoot := filepath.Join(studioRoot(t), "tests", "data", "golden")
	write := os.Getenv("EGA_GOLDEN_WRITE") == "1"

	for _, target := range []string{"robot", "test"} {
		loaded, err := Load(root, target)
		if err != nil {
			t.Fatalf("加载 %s 失败: %v", target, err)
		}
		files := OutputFiles(loaded)
		if len(files) == 0 {
			t.Fatalf("%s 没有生成任何文件", target)
		}
		for _, file := range files {
			relative, err := filepath.Rel(root, file.Path)
			if err != nil {
				t.Fatalf("计算相对路径失败: %v", err)
			}
			relative = filepath.ToSlash(relative)
			expectedPath := filepath.Join(goldenRoot, target, filepath.FromSlash(relative))
			if write {
				if err := os.MkdirAll(filepath.Dir(expectedPath), 0o755); err != nil {
					t.Fatalf("创建基线目录失败: %v", err)
				}
				if err := os.WriteFile(expectedPath, []byte(file.Contents), 0o644); err != nil {
					t.Fatalf("写入基线失败: %v", err)
				}
				t.Logf("已更新 %s/%s", target, relative)
				continue
			}
			expected, err := os.ReadFile(expectedPath)
			if err != nil {
				t.Errorf("%s/%s: 缺少基线文件", target, relative)
				continue
			}
			if string(expected) == file.Contents {
				continue
			}
			t.Errorf("%s/%s: 内容与基线不一致\n%s", target, relative, firstDifference(string(expected), file.Contents))
		}
	}
}

// 写入临时工程后的真实文件也必须与基线一致，并通过一致性检查。
func TestGenerateWritesGoldenContents(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixtureRoot(t))); err != nil {
		t.Fatalf("复制测试工程失败: %v", err)
	}
	for _, target := range []string{"robot", "test"} {
		loaded, err := Load(root, target)
		if err != nil {
			t.Fatal(err)
		}
		result, err := Generate(loaded, true)
		if err != nil {
			t.Fatalf("生成 %s 失败: %v", target, err)
		}
		for _, path := range result.Files {
			relative, err := filepath.Rel(root, path)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join(studioRoot(t), "tests", "data", "golden", target, relative))
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Errorf("%s/%s: 写盘内容与基线不一致", target, relative)
			}
		}
		checked, err := CheckGenerated(loaded)
		if err != nil || !checked.Valid {
			t.Errorf("%s 生成后检查失败: %v %+v", target, err, checked)
		}
	}
}

// firstDifference 给出首个不同的行，便于定位渲染偏差。
func firstDifference(expected, actual string) string {
	expectedLines := strings.Split(expected, "\n")
	actualLines := strings.Split(actual, "\n")
	limit := len(expectedLines)
	if len(actualLines) < limit {
		limit = len(actualLines)
	}
	for index := 0; index < limit; index++ {
		if expectedLines[index] != actualLines[index] {
			return "  首个差异在第 " + itoa(index+1) + " 行\n  期望: " + quote(expectedLines[index]) +
				"\n  实际: " + quote(actualLines[index])
		}
	}
	if len(expectedLines) == len(actualLines) {
		return "  行内容相同但尾字节不同（检查末尾换行）"
	}
	if len(expectedLines) > limit {
		return "  期望文件更长，多余的下一行: " + quote(expectedLines[limit])
	}
	return "  实际文件更长，多余的下一行: " + quote(actualLines[limit])
}

func quote(value string) string {
	replaced := strings.ReplaceAll(value, "\t", "\\t")
	if len(replaced) > 160 {
		replaced = replaced[:160] + "…"
	}
	return "«" + replaced + "»"
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 8)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

func TestScaffoldCreatesOnlyMissingFiles(t *testing.T) {
	work := t.TempDir()
	appDirectory := filepath.Join(work, "app")
	if err := os.MkdirAll(appDirectory, 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(appDirectory, "main.cpp.template"), []byte("// template\n"), 0o644); err != nil {
		t.Fatalf("写入模板失败: %v", err)
	}

	created, err := ScaffoldProject(work)
	if err != nil {
		t.Fatalf("补齐模板失败: %v", err)
	}
	if len(created) != len(scaffoldFiles)+1 {
		t.Errorf("应创建 %d 个文件，实际 %d", len(scaffoldFiles)+1, len(created))
	}
	again, err := ScaffoldProject(work)
	if err != nil {
		t.Fatalf("二次补齐失败: %v", err)
	}
	if len(again) != 0 {
		t.Errorf("重复补齐不应再创建文件，实际 %d", len(again))
	}
	robotHeader, err := os.ReadFile(filepath.Join(appDirectory, "robot.hpp"))
	if err != nil {
		t.Fatalf("读取 robot.hpp 失败: %v", err)
	}
	if !strings.Contains(string(robotHeader), "EGA_ROBOT_DEVICE_MEMBERS") {
		t.Error("robot.hpp 模板内容不符")
	}
}

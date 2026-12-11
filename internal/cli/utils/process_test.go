package utils

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// processEnvironment 把临时目录指到工程内的 build/temp，避免受限终端里
// 编译器读不到 %TEMP% 而直接失败。
func TestProcessEnvironmentRedirectsTemp(t *testing.T) {
	root := t.TempDir()
	environment := processEnvironment(root)

	want := filepath.Join(root, "build", "temp")
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("build/temp 没有创建: %v", err)
	}
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		if got := lastValue(environment, key); got != want {
			t.Fatalf("%s = %q，期望 %q", key, got, want)
		}
	}
}

func TestProcessEnvironmentNormalizesRelativeRoot(t *testing.T) {
	workspace := t.TempDir()
	project := filepath.Join(workspace, "forge")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(workspace)

	environment := processEnvironment("forge")
	want := filepath.Join(project, "build", "temp")
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		got := lastValue(environment, key)
		if !filepath.IsAbs(got) || got != want {
			t.Fatalf("%s = %q，期望绝对路径 %q", key, got, want)
		}
	}
}

func TestProjectRootResolutionAndValidation(t *testing.T) {
	workspace := t.TempDir()
	projectA := makeFakeForgeRoot(t, filepath.Join(workspace, "forge-a"))
	projectB := makeFakeForgeRoot(t, filepath.Join(workspace, "forge-b"))
	t.Chdir(workspace)

	// 相对路径 --root 必须转为绝对路径。
	t.Setenv("EGA_ROOT", projectB)
	got, err := ProjectRoot(&Options{Root: "forge-a"})
	if err != nil {
		t.Fatalf("相对路径 --root 解析失败: %v", err)
	}
	if !filepath.IsAbs(got) || got != projectA {
		t.Fatalf("--root = %q，期望绝对路径 %q", got, projectA)
	}

	// 未传 --root 时回退 EGA_ROOT。
	got, err = ProjectRoot(&Options{})
	if err != nil {
		t.Fatalf("EGA_ROOT 解析失败: %v", err)
	}
	if got != projectB {
		t.Fatalf("EGA_ROOT = %q，期望 %q", got, projectB)
	}

	// 两者都未设置时从当前目录向上查找。
	t.Setenv("EGA_ROOT", "")
	nested := filepath.Join(projectA, "app", "sub")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(nested)
	got, err = ProjectRoot(&Options{})
	if err != nil {
		t.Fatalf("向上查找失败: %v", err)
	}
	if got != projectA {
		t.Fatalf("向上查找 = %q，期望 %q", got, projectA)
	}

	// 不存在的路径应明确报错。
	if _, err := ProjectRoot(&Options{Root: filepath.Join(workspace, "missing")}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("期望不存在错误，实际: %v", err)
	}

	// 传入文件路径（非目录）应明确报错。
	file := filepath.Join(workspace, "not-a-dir.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectRoot(&Options{Root: file}); err == nil || !strings.Contains(err.Error(), "不是目录") {
		t.Fatalf("期望非目录错误，实际: %v", err)
	}

	// 缺少 egaproject.toml 的目录应明确报错。
	plainDir := filepath.Join(workspace, "plain")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectRoot(&Options{Root: plainDir}); err == nil || !strings.Contains(err.Error(), "egaproject.toml") {
		t.Fatalf("期望缺少 egaproject.toml 错误，实际: %v", err)
	}

	// CLI 版本低于 min_cli 时应直接报错，高于或 dev 版本放行。
	if _, err := ProjectRoot(&Options{Root: projectA, CLIVersion: "0.3.9"}); err == nil || !strings.Contains(err.Error(), "min_cli=0.4.0") {
		t.Fatalf("期望 min_cli 版本拦截错误，实际: %v", err)
	}
	if _, err := ProjectRoot(&Options{Root: projectA, CLIVersion: "0.5.0"}); err != nil {
		t.Fatalf("满足 min_cli 时不应报错: %v", err)
	}
	if _, err := ProjectRoot(&Options{Root: projectA, CLIVersion: "dev"}); err != nil {
		t.Fatalf("dev 版本不应被 min_cli 拦截: %v", err)
	}
}

func makeFakeForgeRoot(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const manifest = `manifest_version = 1

[project]
name = "FakeForge"
type = "robot"

[forge]
version = "0.5.0"
min_cli = "0.4.0"

[targets]
default = "robot"

[targets.robot]
variant = "competition"
config = "config/targets/robot.yaml"
generated_dir = "app/generated/"
preset = "arm-release"
`
	if err := os.WriteFile(filepath.Join(dir, "egaproject.toml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// lastValue 取环境变量列表里最后一次出现的值，与 os/exec 的取值规则一致。
func lastValue(environment []string, key string) string {
	value := ""
	for _, entry := range environment {
		if len(entry) > len(key) && entry[:len(key)+1] == key+"=" {
			value = entry[len(key)+1:]
		}
	}
	return value
}

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"egaforge/studio/internal/cli/utils"
)

func runDoctor(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newRootCommand(&utils.Options{}, "0.6.0")
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"doctor"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func TestDoctorScopeAndStrictJSON(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("EGA_ROOT", root)
	out, err := runDoctor(t, "--project-only", "--strict", "--format", "json")
	if err == nil {
		t.Fatal("缺少清单，严格模式应失败")
	}
	var result struct {
		ProjectRoot string `json:"projectRoot"`
		Summary     struct {
			Errors int `json:"errors"`
		} `json:"summary"`
	}
	if json.Unmarshal([]byte(out), &result) != nil || result.ProjectRoot != root || result.Summary.Errors == 0 || strings.Contains(out, `"tools"`) || !strings.Contains(out, `"manifest.missing"`) {
		t.Fatalf("严格模式应先输出完整工程 JSON：%s", out)
	}
	verbose, err := runDoctor(t, "--project-only", "--verbose", "--strict", "--format", "json")
	if err == nil || verbose != out {
		t.Fatalf("--verbose 改变了严格模式的错误或 JSON：%v\n%s", err, verbose)
	}
	out, err = runDoctor(t, "--env-only", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"os", "arch", "tools", "buildReady", "flashReady", "syncReady", "summary"} {
		if _, ok := env[key]; !ok {
			t.Errorf("缺少字段 %s", key)
		}
	}
	if _, ok := env["project"]; ok {
		t.Fatal("--env-only 应忽略 EGA_ROOT")
	}
	out, err = runDoctor(t, "--strict", "--format", "json")
	if err == nil || !json.Valid([]byte(out)) || !strings.Contains(out, `"tools"`) || !strings.Contains(out, `"manifest.missing"`) {
		t.Fatalf("综合报告错误：%s %v", out, err)
	}
	out, err = runDoctor(t, "--project-only")
	if err != nil || !strings.Contains(out, "egaproject.toml") || !strings.Contains(out, "诊断完成") {
		t.Fatalf("默认模式应报告错误且返回成功：%s %v", out, err)
	}
}

func TestDoctorWarningsPassStrict(t *testing.T) {
	root := t.TempDir()
	t.Setenv("EGA_ROOT", t.TempDir())
	for file, data := range map[string]string{
		"egaproject.toml": `manifest_version=1
[project]
name="demo"
type="robot"
[forge]
version="0.5.0"
min_cli="0.4.0"
[sync]
managed=["_cmake/"]
[targets]
default="example"
[targets.example]
config="example.yaml"
generated_dir="app/generated"
preset="arm"
`,
		"CMakePresets.json": `{"configurePresets":[{"name":"arm"}],"buildPresets":[{"name":"arm","configurePreset":"arm"}]}`,
		"example.yaml":      "schema_version: 1\ndevices: {}\n",
		"CMakeLists.txt":    "", "config/project.schema.yaml": "", "_cmake/toolchain": "", "_third_party/file": "", "_egadapter/file": "",
	} {
		full := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runDoctor(t, "--root", root, "--project-only", "--target", "example", "--strict")
	if err != nil || !strings.Contains(out, "[WARN]") || !strings.Contains(out, "ega config generate example") {
		t.Fatalf("仅有警告应成功：%s %v", out, err)
	}
	verbose, err := runDoctor(t, "--root", root, "--project-only", "--verbose", "--strict")
	if err != nil || !strings.Contains(verbose, "_cmake/") || strings.Contains(out, "_cmake/") {
		t.Fatalf("同步规则应仅在详细模式展开：%s %v", verbose, err)
	}
	plainJSON, err := runDoctor(t, "--root", root, "--project-only", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	verboseJSON, err := runDoctor(t, "--root", root, "--project-only", "--format", "json", "--verbose")
	if err != nil || verboseJSON != plainJSON || strings.Contains(plainJSON, "_cmake/") || strings.Contains(plainJSON, "InspectedTargets") {
		t.Fatalf("文本展示明细混入 JSON：%s %v", verboseJSON, err)
	}
}

func TestDoctorBadArguments(t *testing.T) {
	for _, args := range [][]string{{"--project-only", "--env-only"}, {"--all-targets", "--target", "hero"}, {"--env-only", "--target", "hero"}, {"--format", "jsonl"}, {"extra"}} {
		if _, err := runDoctor(t, args...); err == nil {
			t.Errorf("应拒绝参数 %v", args)
		}
	}
}

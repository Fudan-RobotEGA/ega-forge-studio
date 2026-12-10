package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// studioRoot 和 fixtureRoot 分别定位 Studio 源码与独立的测试工程。
// 测试始终读取仓库内的快照，与 Studio 是否作为固件子模块检出无关。
func studioRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("定位 Studio 根目录失败: %v", err)
	}
	return root
}

func fixtureRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join(studioRoot(t), "tests", "data", "project")
}

// setScalar 按缩进路径改写 YAML 里的标量值，不依赖原值。
// 路径形如 {"safety", "recovery", "max_offline_ms"}；找不到对应键就报错。
func setScalar(t *testing.T, source string, path []string, value string) string {
	t.Helper()
	lines := strings.Split(source, "\n")
	searchIndent := 0
	start := 0
	for level, key := range path {
		found := false
		for index := start; index < len(lines); index++ {
			trimmed := strings.TrimSpace(lines[index])
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			indent := len(lines[index]) - len(strings.TrimLeft(lines[index], " "))
			if level == 0 && indent != 0 {
				continue // 顶层键只认缩进为 0 的那一行
			}
			if level > 0 && indent <= searchIndent {
				break // 已经走出父级块
			}
			if !strings.HasPrefix(trimmed, key+":") {
				continue
			}
			if level == len(path)-1 {
				lines[index] = lines[index][:indent] + key + ": " + value
				return strings.Join(lines, "\n")
			}
			searchIndent = indent
			start = index + 1
			found = true
			break
		}
		if !found {
			t.Fatalf("配置里找不到 %s", strings.Join(path, "."))
		}
	}
	return source
}

func TestTrackedTargetsValidate(t *testing.T) {
	root := fixtureRoot(t)
	for _, target := range []string{"robot", "test"} {
		loaded, err := Load(root, target)
		if err != nil {
			t.Fatalf("加载 %s 失败: %v", target, err)
		}
		if problems := Validate(loaded); len(problems) != 0 {
			for _, problem := range problems {
				t.Errorf("%s: %s: %s", target, problem.Path, problem.Message)
			}
		}
	}
}

func TestValidateReportsUnknownFieldAndSchema(t *testing.T) {
	source := []byte("schema_version: 2\nunknown_section: {}\n")
	loaded, err := Parse(".", "x.yaml", "x", source)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	problems := Validate(loaded)
	messages := map[string]string{}
	for _, problem := range problems {
		messages[problem.Path] = problem.Message
	}
	if messages["schema_version"] != "必须为 1" {
		t.Errorf("schema_version 报错缺失或文案不符: %q", messages["schema_version"])
	}
	if messages["unknown_section"] != "不支持的配置字段；发布版本不接受私有配置" {
		t.Errorf("未知顶层字段报错缺失或文案不符: %q", messages["unknown_section"])
	}
}

func describeType(value any) string {
	switch typed := value.(type) {
	case nil:
		return "nil"
	case string:
		return "string:" + typed
	case bool:
		if typed {
			return "bool:true"
		}
		return "bool:false"
	case int64:
		return "int64:" + textOf(typed)
	case float64:
		return "float64:" + textOf(typed)
	default:
		return "other"
	}
}

// brokenFixture 覆盖各类校验规则的错误文案与出现顺序；期望值由 TypeScript 版生成。
func TestBrokenFixtureMatchesExpectedErrors(t *testing.T) {
	source, err := os.ReadFile(filepath.Join(studioRoot(t), "tests", "data", "config", "broken.yaml"))
	if err != nil {
		t.Fatalf("读取测试配置失败: %v", err)
	}
	loaded, err := Parse(".", "data/broken.yaml", "broken", source)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	problems := Validate(loaded)
	got := make([]string, 0, len(problems))
	for _, problem := range problems {
		got = append(got, problem.Path+": "+problem.Message)
	}

	expectedSource, err := os.ReadFile(filepath.Join(studioRoot(t), "tests", "data", "config", "broken.errors.txt"))
	if err != nil {
		t.Fatalf("读取期望错误失败: %v", err)
	}
	want := make([]string, 0, 48)
	for _, line := range strings.Split(string(expectedSource), "\n") {
		if strings.TrimSpace(line) != "" {
			want = append(want, line)
		}
	}

	if len(got) != len(want) {
		t.Fatalf("问题数量 = %d，期望 %d\n实际：\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for index := range want {
		if got[index] != want[index] {
			t.Errorf("第 %d 条不一致\n got: %s\nwant: %s", index+1, got[index], want[index])
		}
	}
}

func validateSources(t *testing.T, source string) map[string]string {
	t.Helper()
	loaded, err := Parse(".", "x.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	messages := map[string]string{}
	for _, problem := range Validate(loaded) {
		messages[problem.Path] = problem.Message
	}
	return messages
}

func TestValidateBmi088RejectsNonSensorFields(t *testing.T) {
	source := `schema_version: 1
devices:
  imu:
    type: bmi088
    port: can1
    tx_id: 0x200
    safety:
      timeout_ms: 100
      on_offline: ignore
`
	messages := validateSources(t, source)
	for _, path := range []string{"devices.imu.tx_id", "devices.imu.safety"} {
		if messages[path] != "不支持的配置字段" {
			t.Errorf("%s 应报告不支持的配置字段，实际 %q", path, messages[path])
		}
	}
	if messages["devices.imu.port"] != "BMI088 使用板上 SPI，不需要配置 port" {
		t.Errorf("port 报错不符: %q", messages["devices.imu.port"])
	}
}

func TestValidateBmi088AllowsSingleInstance(t *testing.T) {
	source := `schema_version: 1
devices:
  imu:
    type: bmi088
  imu2:
    type: bmi088
`
	messages := validateSources(t, source)
	if messages["devices"] != "BMI088 只有一个板上传感器，不能配置多个实例: imu, imu2" {
		t.Errorf("多实例报错不符: %q", messages["devices"])
	}
}

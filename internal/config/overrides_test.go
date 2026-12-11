package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 覆盖项：匹配行可以停在三种状态——已应用、待应用、其它值。
//
// 三种都能应用：apply 把那一行的值改成声明值。换声明值因此不需要先把文件
// 退回 base——上一版声明留下的值也能直接改掉。这是修复前的死锁：文件停在
// 旧声明值上时，检查判定「当前值不匹配 base_value」，apply 跟着拒绝，
// 换个声明值就没有路可走了。

// overrideProject 造一个只有覆盖项的临时项目。
//
// current 是匹配行里现在写着的值，value 与 base 是配置里声明的值。
func overrideProject(t *testing.T, current string, value string, base string) string {
	t.Helper()
	root := t.TempDir()
	source := "void MX_USART1_UART_Init(void)\n{\n  huart1.Init.BaudRate = " +
		current + ";\n}\n"
	path := filepath.Join(root, "_third_party", "usart.c")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatalf("写入源文件失败: %v", err)
	}
	yaml := "schema_version: 1\noverrides:\n  uart1_baudrate:\n" +
		"    file: _third_party/usart.c\n" +
		"    match: huart1.Init.BaudRate\n" +
		"    value: " + value + "\n" +
		"    base_value: " + base + "\n"
	configPath := filepath.Join(root, "config", "targets", "robot.yaml")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(configPath, []byte(yaml), 0o644); err != nil {
		t.Fatalf("写入配置失败: %v", err)
	}
	if err := os.WriteFile(ManifestPath(root), []byte(validManifestSample), 0o644); err != nil {
		t.Fatalf("写入项目清单失败: %v", err)
	}
	return root
}

// overrideLoad 读回临时项目的配置。
func overrideLoad(t *testing.T, root string) *Config {
	t.Helper()
	loaded, err := Load(root, "robot")
	if err != nil {
		t.Fatalf("加载配置失败: %v", err)
	}
	return loaded
}

// overrideSource 读回被覆盖的源文件。
func overrideSource(t *testing.T, root string) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(root, "_third_party", "usart.c"))
	if err != nil {
		t.Fatalf("读取源文件失败: %v", err)
	}
	return string(source)
}

func TestCheckOverridesAcceptsBaseState(t *testing.T) {
	// 文件里是 CubeMX 的基准值：还没应用过，这是正常状态。
	root := overrideProject(t, "115200", "3000000", "115200")
	if problems := CheckOverrides(overrideLoad(t, root)); len(problems) > 0 {
		t.Errorf("基准值不该算问题: %v", problems)
	}
}

func TestCheckOverridesAcceptsAppliedState(t *testing.T) {
	// 文件里已经是声明值：工具自己应用完的结果不该被自己判成异常。
	root := overrideProject(t, "3000000", "3000000", "115200")
	if problems := CheckOverrides(overrideLoad(t, root)); len(problems) > 0 {
		t.Errorf("已应用不该算问题: %v", problems)
	}
}

func TestCheckOverridesRejectsMissingMatch(t *testing.T) {
	// match 定位不到行是结构性问题，工具改不动。
	root := overrideProject(t, "115200", "3000000", "115200")
	path := filepath.Join(root, "_third_party", "usart.c")
	if err := os.WriteFile(path, []byte("void other(void)\n{\n}\n"), 0o644); err != nil {
		t.Fatalf("写入源文件失败: %v", err)
	}
	problems := CheckOverrides(overrideLoad(t, root))
	if len(problems) == 0 {
		t.Fatal("match 定位不到行时应当报出来")
	}
	if !strings.Contains(problems[0], "必须恰好一行") {
		t.Errorf("应当报出匹配行数不对: %v", problems)
	}
}

func TestCheckOverridesRequiresBaseValue(t *testing.T) {
	root := overrideProject(t, "115200", "3000000", "115200")
	path := filepath.Join(root, "config", "targets", "robot.yaml")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	trimmed := strings.Replace(string(source), "    base_value: 115200\n", "", 1)
	if err := os.WriteFile(path, []byte(trimmed), 0o644); err != nil {
		t.Fatalf("写入配置失败: %v", err)
	}
	problems := CheckOverrides(overrideLoad(t, root))
	if len(problems) == 0 {
		t.Fatal("缺 base_value 时应当报出来")
	}
	if !strings.Contains(problems[0], "base_value") {
		t.Errorf("应当报出缺 base_value: %v", problems)
	}
}

func TestApplyOverridesWritesDeclaredValue(t *testing.T) {
	root := overrideProject(t, "115200", "3000000", "115200")
	changed, err := ApplyOverrides(overrideLoad(t, root))
	if err != nil {
		t.Fatalf("应用失败: %v", err)
	}
	if len(changed) != 1 {
		t.Errorf("应当改一个文件，实际 %d 个: %v", len(changed), changed)
	}
	if !strings.Contains(overrideSource(t, root), "BaudRate = 3000000;") {
		t.Errorf("文件里应当是声明值:\n%s", overrideSource(t, root))
	}
}

func TestApplyOverridesIsNoopWhenAlreadyApplied(t *testing.T) {
	// 已应用：文件不动，也不列进结果。
	root := overrideProject(t, "3000000", "3000000", "115200")
	before := overrideSource(t, root)
	changed, err := ApplyOverrides(overrideLoad(t, root))
	if err != nil {
		t.Fatalf("应用失败: %v", err)
	}
	if len(changed) != 0 {
		t.Errorf("已应用时不该有改动: %v", changed)
	}
	if after := overrideSource(t, root); after != before {
		t.Errorf("已应用时文件不该变:\n%s", after)
	}
}

func TestApplyOverridesReplacesValueFromPreviousDeclaration(t *testing.T) {
	// 修复前的死锁：文件里是上一版声明的值，声明又改了。
	// 旧行为：检查判「当前值不匹配 base_value」，apply 跟着拒绝。
	root := overrideProject(t, "3000000", "115200", "115200")
	changed, err := ApplyOverrides(overrideLoad(t, root))
	if err != nil {
		t.Fatalf("应用失败: %v", err)
	}
	if len(changed) != 1 {
		t.Errorf("应当改一个文件，实际 %d 个: %v", len(changed), changed)
	}
	if !strings.Contains(overrideSource(t, root), "BaudRate = 115200;") {
		t.Errorf("文件里应当是新的声明值:\n%s", overrideSource(t, root))
	}
}

func TestOverrideStatusesReportsEachState(t *testing.T) {
	root := overrideProject(t, "115200", "3000000", "115200")
	statuses := OverrideStatuses(overrideLoad(t, root))
	if len(statuses) != 1 {
		t.Fatalf("应当有一个覆盖项，实际 %d 个", len(statuses))
	}
	status := statuses[0]
	if status.Current != "115200" || status.Declared != "3000000" || status.Base != "115200" {
		t.Errorf("状态不对: %+v", status)
	}
	if !status.AtBase || status.Applied {
		t.Errorf("应当是待应用状态: %+v", status)
	}
}

func TestFindOverrideValueRespectsNumberBoundary(t *testing.T) {
	// 115200 不能被当成 1152000 的一部分。
	line := "  huart1.Init.BaudRate = 1152000;"
	if index := findOverrideValue(line, 115200); index >= 0 {
		t.Errorf("115200 不该在 1152000 里被认出来（位置 %d）", index)
	}
	if index := findOverrideValue(line, 1152000); index < 0 {
		t.Error("应当找出 1152000")
	}
}

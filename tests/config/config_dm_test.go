package config

import (
	"strings"
	"testing"
)

// withDmDevice 在 devices 段末尾插入一个 DM 电机块。
// 测试不依赖项目当前配置里有没有 DM 电机；调用方要传入项目里不会出现的名字，
// 否则会和已有设备重名。
func withDmDevice(t *testing.T, source, name string, extra ...string) string {
	t.Helper()
	marker := "\ndebug:"
	index := strings.Index(source, marker)
	if index < 0 {
		t.Fatalf("robot.yaml 里找不到 debug 段")
	}
	block := "  " + name + ":\n    type: dm_motor\n    port: can2\n    tx_id: 0x300\n" +
		"    rx_id: 0x301\n    model: dm6248p\n"
	for _, line := range extra {
		block += line + "\n"
	}
	return source[:index] + "\n" + block + source[index:]
}

func TestDmReversedGeneratesDirection(t *testing.T) {
	source := withDmDevice(t, robotSource(t), "dmprobe", "    reversed: true")
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderDeviceConfig(loaded)
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "dmprobe_(") {
			continue
		}
		if !strings.Contains(line, "ega::device::dm_motor::Direction::reversed") {
			t.Fatalf("dmprobe 未生成反向方向: %s", line)
		}
		return
	}
	t.Fatal("生成结果里找不到 dmprobe_ 构造")
}

func TestDmReversedRejectsNonBoolean(t *testing.T) {
	source := withDmDevice(t, robotSource(t), "dmprobe", "    reversed: 1")
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	for _, problem := range Validate(loaded) {
		if problem.Path == "devices.dmprobe.reversed" {
			if problem.Message != "必须是布尔值" {
				t.Fatalf("报错文案不符: %q", problem.Message)
			}
			return
		}
	}
	t.Fatal("reversed: 1 没有被拒绝")
}

// DM 电机要拿到离线容忍标志：ignore 放行，其余都要停住自己。
func TestDmOfflinePolicyGeneratesTolerance(t *testing.T) {
	for _, testCase := range []struct {
		policy string
		want   string
	}{
		{policy: "ignore", want: "inline constexpr bool offline_tolerant = true;"},
		{policy: "stop", want: "inline constexpr bool offline_tolerant = false;"},
		{policy: "disable_all", want: "inline constexpr bool offline_tolerant = false;"},
	} {
		source := withDmDevice(t, robotSource(t), "dmprobe",
			"    safety:", "      timeout_ms: 500", "      on_offline: "+testCase.policy)
		loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		text := RenderDeviceConfig(loaded)
		if !strings.Contains(text, testCase.want) {
			t.Errorf("策略 %s 未生成 %q", testCase.policy, testCase.want)
		}
	}
}

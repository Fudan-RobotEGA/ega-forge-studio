package config

import (
	"strings"
	"testing"
)

// 自定义设备的协议与命令都在 app/custom/<实例名>.hpp 的用户代码里，
// 配置只负责实例接线：端口决定链路，CAN 收发 ID 成对出现，安全策略沿用现有取值。

const customDeviceSource = `schema_version: 1
devices:
  scale:
    type: custom
    port: uart7
    safety:
      timeout_ms: 100
      on_offline: disable_all
  gripper:
    type: custom
    port: can2
    tx_id: 0x123
    rx_id: 0x124
    safety:
      timeout_ms: 200
      on_offline: stop
  lamp:
    type: custom
    port: uart1
    safety:
      timeout_ms: 500
      on_offline: ignore
`

func TestPascalCase(t *testing.T) {
	cases := map[string]string{
		"scale":      "Scale",
		"dm_gripper": "DmGripper",
		"my_scale2":  "MyScale2",
		"a__b":       "AB",
		"":           "Device",
	}
	for input, want := range cases {
		if got := pascalCase(input); got != want {
			t.Errorf("pascalCase(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestValidateCustomDeviceAcceptsBothLinks(t *testing.T) {
	messages := validateSources(t, customDeviceSource)
	for path, message := range messages {
		if strings.HasPrefix(path, "devices.") {
			t.Errorf("%s 不应报错: %s", path, message)
		}
	}
}

func TestValidateCustomDeviceLinkRules(t *testing.T) {
	cases := []struct {
		name    string
		source  string
		path    string
		message string
	}{
		{
			name: "CAN 缺少 rx_id",
			source: `schema_version: 1
devices:
  gripper:
    type: custom
    port: can2
    tx_id: 0x123
`,
			path:    "devices.gripper",
			message: "CAN 自定义设备必须同时配置 tx_id 和 rx_id",
		},
		{
			name: "UART 带 CAN ID",
			source: `schema_version: 1
devices:
  scale:
    type: custom
    port: uart7
    tx_id: 0x123
`,
			path:    "devices.scale",
			message: "UART 自定义设备不需要 tx_id 和 rx_id",
		},
		{
			name: "不接受协议字段表",
			source: `schema_version: 1
devices:
  scale:
    type: custom
    port: uart7
    protocol:
      tx:
        fields: []
      rx:
        fields: []
`,
			path:    "devices.scale.protocol",
			message: "该设备类型不支持自定义载荷协议",
		},
		{
			name: "不接受型号等多余字段",
			source: `schema_version: 1
devices:
  scale:
    type: custom
    port: uart7
    model: m3508
`,
			path:    "devices.scale.model",
			message: "不支持的配置字段",
		},
		{
			name: "非电机非自定义仍然不支持 stop",
			source: `schema_version: 1
devices:
  remote:
    type: fsi6x
    port: uart5
    safety:
      timeout_ms: 100
      on_offline: stop
`,
			path:    "devices.remote.safety.on_offline",
			message: "只有电机设备和自定义设备支持 stop",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			messages := validateSources(t, testCase.source)
			if messages[testCase.path] != testCase.message {
				t.Errorf("%s 报错不符: %q", testCase.path, messages[testCase.path])
			}
		})
	}
}

// 有些协议（例如 EC 系列电机）控制与反馈共用一个标识符，只有自定义设备允许
// 自己的 tx_id 与 rx_id 相同；跨设备与其它设备类型仍然按冲突处理。
func TestValidateCustomDeviceSharedCanID(t *testing.T) {
	source := `schema_version: 1
devices:
  ec_a2806:
    type: custom
    port: can1
    tx_id: 0x001
    rx_id: 0x001
    safety:
      timeout_ms: 500
      on_offline: stop
`
	messages := validateSources(t, source)
	for path, message := range messages {
		if strings.HasPrefix(path, "devices.") {
			t.Errorf("%s 不应报错: %s", path, message)
		}
	}
}

func TestValidateSharedCanIDStillGuardsConflicts(t *testing.T) {
	cases := []struct {
		name    string
		source  string
		path    string
		message string
	}{
		{
			name: "自定义设备之间仍然冲突",
			source: `schema_version: 1
devices:
  first:
    type: custom
    port: can1
    tx_id: 0x001
    rx_id: 0x001
  second:
    type: custom
    port: can1
    tx_id: 0x001
    rx_id: 0x001
`,
			path:    "devices.second.tx_id",
			message: "与 devices.first.tx_id 冲突",
		},
		{
			name: "自定义设备与其它设备仍然冲突",
			source: `schema_version: 1
devices:
  dm00:
    type: dm_motor
    port: can2
    tx_id: 0x01
    rx_id: 0x11
    model: dm4340p
  ec_a2806:
    type: custom
    port: can2
    tx_id: 0x01
    rx_id: 0x01
`,
			path:    "devices.ec_a2806.tx_id",
			message: "与 devices.dm00.tx_id 冲突",
		},
		{
			name: "非自定义设备不能收发同 ID",
			source: `schema_version: 1
devices:
  dm00:
    type: dm_motor
    port: can2
    tx_id: 0x01
    rx_id: 0x01
    model: dm4340p
`,
			path:    "devices.dm00.rx_id",
			message: "与 devices.dm00.tx_id 冲突",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			messages := validateSources(t, testCase.source)
			if messages[testCase.path] != testCase.message {
				t.Errorf("%s 报错不符: %q", testCase.path, messages[testCase.path])
			}
		})
	}
}

func renderCustom(t *testing.T) *Config {
	t.Helper()
	loaded, err := Parse(".", "x.yaml", "robot", []byte(customDeviceSource))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if problems := Validate(loaded); len(problems) != 0 {
		t.Fatalf("配置应当有效，实际问题: %v", problems)
	}
	return loaded
}

func TestRenderCustomDeviceInstances(t *testing.T) {
	output := RenderDeviceConfig(renderCustom(t))

	for _, want := range []string{
		`#include "custom/scale.hpp"`,
		`#include "custom/gripper.hpp"`,
		`inline constexpr auto port = ega::comm::Port::uart7;`,
		`inline constexpr const char* type = "custom";`,
		`inline constexpr std::uint16_t watchdog_timeout_ms = 100U;`,
		`inline constexpr std::uint32_t tx_id = 0x123U;`,
		`inline constexpr std::uint32_t rx_id = 0x124U;`,
		"ega::app::custom::Scale scale_;",
		"ega::app::custom::Gripper gripper_;",
		"ega::app::custom::Lamp lamp_;",
		"scale_(ega::generated::device_config_ega::scale::port, ega::generated::device_config_ega::scale::watchdog_timeout_ms, ega::generated::device_config_ega::scale::offline_tolerant)",
		"gripper_(ega::generated::device_config_ega::gripper::port, ega::generated::device_config_ega::gripper::tx_id, ega::generated::device_config_ega::gripper::rx_id, ega::generated::device_config_ega::gripper::watchdog_timeout_ms, ega::generated::device_config_ega::gripper::offline_tolerant)",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("device_instances 生成物缺少 %q", want)
		}
	}

	// ignore 策略的设备离线后照常放行，其余策略都要停住自己。
	if !strings.Contains(output, "inline constexpr bool offline_tolerant = true;") {
		t.Error("ignore 策略应生成 offline_tolerant = true")
	}
	if strings.Count(output, "inline constexpr bool offline_tolerant = false;") != 2 {
		t.Error("disable_all 与 stop 策略应生成 offline_tolerant = false")
	}
}

func TestRenderCustomDeviceCanWhitelist(t *testing.T) {
	output := RenderCanConfig(renderCustom(t))
	if !strings.Contains(output, "0x124U") {
		t.Errorf("自定义 CAN 设备的 rx_id 应进入接收白名单:\n%s", output)
	}
}

func TestRenderCustomDeviceSafety(t *testing.T) {
	output := RenderRobotSafety(renderCustom(t))

	// 停机与恢复无条件覆盖自定义设备，不看 on_offline。
	for _, want := range []string{
		"scale_.safe_stop();",
		"gripper_.safe_stop();",
		"lamp_.safe_stop();",
		"scale_.safe_restore();",
		"gripper_.safe_restore();",
		"lamp_.safe_restore();",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("robot_safety 生成物缺少 %q", want)
		}
	}

	// 只有 disable_all 参与整机升级判定。
	if !strings.Contains(output, "scale_.offline_streak_us() >") {
		t.Error("disable_all 设备应参与整机停机判定")
	}
	if strings.Contains(output, "gripper_.offline_streak_us() >") ||
		strings.Contains(output, "lamp_.offline_streak_us() >") {
		t.Error("非 disable_all 设备不应参与整机停机判定")
	}
}

func TestRenderCustomDeviceStartup(t *testing.T) {
	output := RenderRobotStartup(renderCustom(t))

	for _, want := range []string{
		"inline bool wait_scale(",
		"inline bool wait_gripper(",
		"inline bool wait_lamp(",
		"[&robot]() { return robot.scale_.is_online(); }",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("robot_startup 生成物缺少 %q", want)
		}
	}

	// 启动等待只认 stop 策略；自定义设备没有统一的零命令接口，不补零。
	if !strings.Contains(output, "if (!wait_gripper(robot))") {
		t.Error("stop 策略的自定义设备应纳入 wait_actuators")
	}
	for _, unwanted := range []string{"if (!wait_scale(robot))", "if (!wait_lamp(robot))"} {
		if strings.Contains(output, unwanted) {
			t.Errorf("非 stop 策略的自定义设备不应纳入 wait_actuators: %q", unwanted)
		}
	}
	if strings.Contains(output, "robot.scale_.send") || strings.Contains(output, "robot.gripper_.command") {
		t.Error("自定义设备不应生成零命令补偿")
	}
}

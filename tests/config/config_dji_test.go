package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// robotSource 读取测试工程的 robot.yaml 快照，测试只替换 wheels 块，
// 其余配置保持有效，避免为了单个断言复刻整份配置。
func robotSource(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtureRoot(t), "config", "targets", "robot.yaml"))
	if err != nil {
		t.Fatalf("读取 robot.yaml 失败: %v", err)
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

// withWheels 用 block 替换 wheels 设备块（含 "wheels:" 行）。
func withWheels(t *testing.T, source, block string) string {
	t.Helper()
	start := strings.Index(source, "  wheels:\n")
	end := strings.Index(source, "\n  rfid:")
	if start < 0 || end < 0 || end < start {
		t.Fatalf("robot.yaml 里找不到 wheels/rfid 块")
	}
	return source[:start] + block + "\n" + source[end+1:]
}

// wheelsProblems 只返回 wheels 设备名下的校验结果。
func wheelsProblems(t *testing.T, source string) map[string]string {
	t.Helper()
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	problems := map[string]string{}
	for _, problem := range Validate(loaded) {
		if strings.HasPrefix(problem.Path, "devices.wheels") {
			problems[problem.Path] = problem.Message
		}
	}
	return problems
}

func djiWheelsBlock(tx, model, rxIDs, ratios string) string {
	return "  wheels:\n    type: dji_motor_group\n    port: can3\n    tx_id: " + tx +
		"\n    model: " + model + "\n    rx_ids: " + rxIDs + "\n    reduction_ratio: " + ratios
}

func TestDjiFramesAcceptSlotAlignedGroups(t *testing.T) {
	cases := []struct{ name, block string }{
		{"m3508 主帧 1-4", djiWheelsBlock("0x200", "m3508", "[0x201, 0x202, 0x203, 0x204]", "[0, 0, 0, 0]")},
		{"m3508 副帧 5-8", djiWheelsBlock("0x1ff", "m3508", "[0x205, 0x206, 0, 0]", "[0, 0, 0, 0]")},
		{"gm6020 流控帧", djiWheelsBlock("0x1fe", "gm6020", "[0x205, 0x0, 0x0, 0x0]", "[0, 0, 0, 0]")},
		{"gm6020 电压帧 5-7", djiWheelsBlock("0x2ff", "gm6020", "[0x209, 0x20a, 0x20b, 0x0]", "[0, 0, 0, 0]")},
		{"gm6020 电流帧 5-7", djiWheelsBlock("0x2fe", "gm6020", "[0x209, 0x20a, 0x20b, 0x0]", "[0, 0, 0, 0]")},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			problems := wheelsProblems(t, withWheels(t, robotSource(t), testCase.block))
			for path, message := range problems {
				t.Errorf("%s: %s", path, message)
			}
		})
	}
}

func TestDjiFramesRejectNonCommandFrames(t *testing.T) {
	block := djiWheelsBlock("0x206", "m3508", "[0x206, 0, 0, 0]", "[0, 0, 0, 0]")
	problems := wheelsProblems(t, withWheels(t, robotSource(t), block))
	want := "不是 DJI 电机控制帧，无法下发命令"
	if problems["devices.wheels.tx_id"] != want {
		t.Errorf("tx_id 报错不符: %q", problems["devices.wheels.tx_id"])
	}
}

func TestDjiFramesRejectModelMismatch(t *testing.T) {
	block := djiWheelsBlock("0x1fe", "m3508", "[0x205, 0, 0, 0]", "[0, 0, 0, 0]")
	problems := wheelsProblems(t, withWheels(t, robotSource(t), block))
	want := "型号 m3508 不支持控制帧 0x1fe，可用 0x200、0x1ff"
	if problems["devices.wheels.tx_id"] != want {
		t.Errorf("tx_id 报错不符: %q", problems["devices.wheels.tx_id"])
	}
}

// rx_ids 的位置就是物理槽位：把两台电机对调必须报错，否则命令会发给
// 另一台电机。
func TestDjiFramesRejectMisplacedSlots(t *testing.T) {
	block := djiWheelsBlock("0x200", "m3508", "[0x202, 0x201, 0, 0]", "[0, 0, 0, 0]")
	problems := wheelsProblems(t, withWheels(t, robotSource(t), block))
	for _, index := range []string{"0", "1"} {
		path := "devices.wheels.rx_ids[" + index + "]"
		if problems[path] == "" {
			t.Errorf("%s 缺少报错: %v", path, problems)
		}
	}
}

func TestDjiFramesRejectUnusedSlot(t *testing.T) {
	block := djiWheelsBlock("0x2ff", "gm6020", "[0x209, 0x20a, 0x20b, 0x20c]", "[0, 0, 0, 0]")
	problems := wheelsProblems(t, withWheels(t, robotSource(t), block))
	want := "0x2ff 只有 3 个槽位，该位置只能写 0"
	if problems["devices.wheels.rx_ids[3]"] != want {
		t.Errorf("rx_ids[3] 报错不符: %q", problems["devices.wheels.rx_ids[3]"])
	}
}

func TestDjiRemovedGm6020CurrentHasMigrationHint(t *testing.T) {
	block := djiWheelsBlock("0x1ff", "gm6020_current", "[0x205, 0, 0, 0]", "[0, 0, 0, 0]")
	problems := wheelsProblems(t, withWheels(t, robotSource(t), block))
	want := "gm6020_current 已删除，请改用 gm6020 并由 tx_id 选择电压帧或电流帧"
	if problems["devices.wheels.model"] != want {
		t.Errorf("model 报错不符: %q", problems["devices.wheels.model"])
	}
}

func TestReductionRatioRejectsNegative(t *testing.T) {
	block := djiWheelsBlock("0x200", "m3508", "[0x201, 0x202, 0, 0]", "[0, -1, 0, 0]")
	problems := wheelsProblems(t, withWheels(t, robotSource(t), block))
	if problems["devices.wheels.reduction_ratio[1]"] == "" {
		t.Errorf("negative ratio 缺少报错: %v", problems)
	}
}

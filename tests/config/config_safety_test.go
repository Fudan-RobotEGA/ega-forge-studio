package config

import (
	"strings"
	"testing"
)

// withWheelsPolicy 把 wheels 的离线策略换成指定值。
func withWheelsPolicy(t *testing.T, source, policy string) string {
	t.Helper()
	old := "      on_offline: disable_all"
	if !strings.Contains(source, old) {
		t.Fatalf("robot.yaml 里找不到 wheels 的 on_offline")
	}
	return strings.Replace(source, old, "      on_offline: "+policy, 1)
}

func TestSafetyPolicyGeneratesRobotHooks(t *testing.T) {
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(robotSource(t)))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotSafety(loaded)
	for _, want := range []string{
		"inline constexpr bool master_enable = ",
		"inline bool Robot::safety_update()",
		"inline void Robot::safety_output()",
		"inline bool Robot::set_output_allowed(const bool allowed)",
		"inline bool Robot::output_allowed() const",
		"wheels_.safe_stop();",
		"wheels_.safe_restore();",
		"wheels_.offline_streak_us() >",
		"ega::bsp::system::restart();",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("生成的安全策略缺少 %q", want)
		}
	}
}

// 决策与动作必须分开：safety_update 不碰执行器，safety_output 才停机。
func TestSafetyDecisionDoesNotActuate(t *testing.T) {
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(robotSource(t)))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotSafety(loaded)
	start := strings.Index(text, "inline bool Robot::safety_update()")
	end := strings.Index(text, "inline void Robot::safety_output()")
	if start < 0 || end < 0 || start >= end {
		t.Fatal("生成的安全策略缺少 safety_update/safety_output")
	}
	decision := text[start:end]
	for _, unexpected := range []string{"safe_stop();", "safe_restore();", "system::restart();"} {
		if strings.Contains(decision, unexpected) {
			t.Errorf("safety_update 不应执行 %q", unexpected)
		}
	}
}

// 三种策略：ignore 完全放行，stop 与 disable_all 都先停住自己，
// 只有 disable_all 会在连续离线超限后升级到整机停机并重启。
func TestSafetyPoliciesSelectEscalation(t *testing.T) {
	for _, testCase := range []struct {
		policy   string
		inGlobal bool
		tolerant bool
	}{
		{policy: "ignore", inGlobal: false, tolerant: true},
		{policy: "stop", inGlobal: false, tolerant: false},
		{policy: "disable_all", inGlobal: true, tolerant: false},
	} {
		source := withWheelsPolicy(t, robotSource(t), testCase.policy)
		loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		safety := RenderRobotSafety(loaded)
		inGlobal := strings.Contains(safety, "wheels_.offline_streak_us()")
		if inGlobal != testCase.inGlobal {
			t.Errorf("策略 %s 的整机升级判定 = %v，期望 %v",
				testCase.policy, inGlobal, testCase.inGlobal)
		}
		device := RenderDeviceConfig(loaded)
		want := "inline constexpr bool offline_tolerant = false;"
		if testCase.tolerant {
			want = "inline constexpr bool offline_tolerant = true;"
		}
		if !strings.Contains(device, want) {
			t.Errorf("策略 %s 未生成 %q", testCase.policy, want)
		}
	}
}

// 排空倒计时必须排在输出闸门之前：应用关掉闸门时重启照样推进，
// 否则整机停在排空状态里永远不重启。
func TestSafetyDrainAdvancesBeforeOutputGate(t *testing.T) {
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(robotSource(t)))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotSafety(loaded)
	start := strings.Index(text, "inline bool Robot::safety_update()")
	end := strings.Index(text, "inline void Robot::safety_output()")
	if start < 0 || end < 0 || start >= end {
		t.Fatal("生成的安全策略缺少 safety_update/safety_output")
	}
	decision := text[start:end]
	drain := strings.Index(decision, "fault_state_ == FaultState::draining")
	gate := strings.Index(decision, "!output_allowed_")
	if drain < 0 || gate < 0 {
		t.Fatal("safety_update 缺少排空判断或输出闸门判断")
	}
	if drain > gate {
		t.Error("排空判断必须排在输出闸门判断之前")
	}
}

// 传感器与执行器同构：disable_all 一律按连续离线时长判断，
// 不再是看门狗一超时就整机重启。
func TestSafetySensorEscalationUsesOfflineStreak(t *testing.T) {
	source := setScalar(t, robotSource(t),
		[]string{"devices", "referee", "safety", "on_offline"}, "disable_all")
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotSafety(loaded)
	if !strings.Contains(text, "referee_.offline_streak_us() >") {
		t.Error("传感器的整机升级判定没有使用连续离线时长")
	}
	if strings.Contains(text, "!referee_.is_online()") {
		t.Error("传感器不应再按看门狗超时立即升级")
	}
}

func TestSafetyMasterEnableIsOptional(t *testing.T) {
	source := robotSource(t)
	start := strings.Index(source, "safety:\n")
	end := strings.Index(source, "\ndevices:")
	if start < 0 || end < 0 {
		t.Fatal("robot.yaml 里找不到 safety 段")
	}
	source = source[:start] + source[end+1:]
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	for _, problem := range Validate(loaded) {
		if strings.HasPrefix(problem.Path, "safety") {
			t.Fatalf("省略 master_enable 不应报错: %s: %s", problem.Path, problem.Message)
		}
	}
	if !strings.Contains(RenderRobotSafety(loaded), "master_enable = false;") {
		t.Fatal("省略 master_enable 时默认应为 false")
	}
}

func TestSafetyMasterEnableComesFromConfig(t *testing.T) {
	for _, value := range []string{"true", "false"} {
		source := setScalar(t, robotSource(t),
			[]string{"safety", "master_enable"}, value)
		loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		want := "inline constexpr bool master_enable = " + value + ";"
		if !strings.Contains(RenderRobotSafety(loaded), want) {
			t.Errorf("master_enable: %s 没有写进生成代码", value)
		}
	}
}

func TestSafetyTimeoutOverridesDeviceWatchdog(t *testing.T) {
	source := strings.Replace(robotSource(t), "      timeout_ms: 200\n      on_offline: disable_all", "      timeout_ms: 350\n      on_offline: disable_all", 1)
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderDeviceConfig(loaded)
	start := strings.Index(text, "namespace wheels {")
	if start < 0 {
		t.Fatal("生成结果里找不到 wheels")
	}
	end := strings.Index(text[start:], "} // namespace wheels")
	if end < 0 {
		t.Fatal("wheels 命名空间没有结束")
	}
	if !strings.Contains(text[start:start+end], "watchdog_timeout_ms = 350U;") {
		t.Fatal("safety.timeout_ms 没有写进设备配置")
	}
}

// 恢复预算：阈值与排空周期都写进生成代码。
func TestSafetyRecoveryLimitsComeFromConfig(t *testing.T) {
	source := setScalar(t, robotSource(t),
		[]string{"safety", "recovery", "max_offline_ms"}, "350")
	source = setScalar(t, source,
		[]string{"safety", "recovery", "drain_cycles"}, "7")
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotSafety(loaded)
	for _, want := range []string{
		"inline constexpr std::uint32_t recovery_max_offline_us = 350000U;",
		"inline constexpr std::uint16_t restart_drain_cycles = 7U;",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("生成的安全策略缺少 %q", want)
		}
	}
}

func TestSafetyRecoveryLimitIsConfigurable(t *testing.T) {
	source := setScalar(t, robotSource(t),
		[]string{"safety", "recovery", "max_offline_ms"}, "350")
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !strings.Contains(RenderRobotSafety(loaded), "recovery_max_offline_us = 350000U;") {
		t.Fatal("recovery.max_offline_ms 没有写进生成代码")
	}
}

func TestSafetyRejectsInvalidRecoveryLimit(t *testing.T) {
	source := setScalar(t, robotSource(t),
		[]string{"safety", "recovery", "max_offline_ms"}, "0")
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	for _, problem := range Validate(loaded) {
		if problem.Path == "safety.recovery.max_offline_ms" {
			return
		}
	}
	t.Fatal("recovery.max_offline_ms 为 0 没有被拒绝")
}

func TestSafetyRejectsStopForNonMotor(t *testing.T) {
	source := strings.Replace(robotSource(t), "      on_offline: ignore", "      on_offline: stop", 1)
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	for _, problem := range Validate(loaded) {
		if problem.Path == "devices.referee.safety.on_offline" {
			if problem.Message != "只有电机设备支持 stop" {
				t.Fatalf("报错文案不符: %q", problem.Message)
			}
			return
		}
	}
	t.Fatal("非电机设备使用 stop 没有被拒绝")
}

func TestSafetyRejectsBmi088(t *testing.T) {
	source := strings.Replace(robotSource(t), "  imu:\n    type: bmi088\n", "  imu:\n    type: bmi088\n    safety:\n      timeout_ms: 100\n      on_offline: ignore\n", 1)
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(source))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	for _, problem := range Validate(loaded) {
		if problem.Path == "devices.imu.safety" {
			return
		}
	}
	t.Fatal("BMI088 的 safety 字段没有被拒绝")
}

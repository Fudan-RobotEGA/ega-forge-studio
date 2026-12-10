package config

import (
	"strings"
	"testing"
)

// startupSource 注入一台 DM 电机，启动代码的等待与补零断言不依赖项目当前配置。
func startupSource(t *testing.T) string {
	t.Helper()
	return withDmDevice(t, robotSource(t), "dm10")
}

func TestRobotStartupGeneratesDeviceWaits(t *testing.T) {
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(startupSource(t)))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotStartup(loaded)
	for _, want := range []string{
		"inline bool wait_imu(Robot& robot",
		"return robot.imu_.sensor_valid();",
		"return robot.wheels_.online();",
		"return robot.dm10_.is_online();",
		"inline void wait_actuators(Robot& robot)",
		"if (!wait_wheels(robot))",
		"if (!wait_dm10(robot))",
		"ega::bsp::system::restart();",
		"while (!robot.output_allowed())",
		"robot.safety_output();",
		"(void)robot.set_output_allowed(true);",
		"(void)robot.dm10_.command_torque(0.0F);",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("启动代码缺少 %q", want)
		}
	}
}

func TestRobotStartupDefersMasterWaitToEnable(t *testing.T) {
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(robotSource(t)))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotStartup(loaded)
	prepare := strings.Index(text, "inline void prepare(Robot& robot)")
	enable := strings.Index(text, "inline void enable(Robot& robot)")
	if prepare < 0 || enable < 0 || prepare >= enable {
		t.Fatalf("启动代码缺少 prepare/enable 顺序")
	}
	if strings.Contains(text[prepare:enable], "wait_output_allowed(robot);") {
		t.Error("prepare 不应等待输出许可，否则用户代码没有机会打开它")
	}
	if strings.Contains(text[prepare:enable], "wait_actuators(robot);") {
		t.Error("prepare 不应等待执行器，DM 未使能时不会应答")
	}
	if !strings.Contains(text[enable:], "wait_output_allowed(robot);") {
		t.Error("enable 应等待输出许可")
	}
	if !strings.Contains(text[enable:], "wait_actuators(robot);") {
		t.Error("enable 应在使能后确认执行器在线")
	}
}

// master_enable 是初始输出许可：启动准备之后框架自己放行，
// 为 false 时保持停机，等应用调用 set_output_allowed(true)。
func TestRobotStartupHonorsMasterEnable(t *testing.T) {
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(robotSource(t)))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotStartup(loaded)
	prepare := strings.Index(text, "inline void prepare(Robot& robot)")
	enable := strings.Index(text, "inline void enable(Robot& robot)")
	if prepare < 0 || enable < 0 || prepare >= enable {
		t.Fatalf("启动代码缺少 prepare/enable 顺序")
	}
	body := text[prepare:enable]
	if !strings.Contains(body, "ega::generated::robot_safety::master_enable") {
		t.Error("prepare 应按 master_enable 决定是否放行")
	}
	if !strings.Contains(body, "robot.set_output_allowed(true);") {
		t.Error("prepare 应在初始允许出力时恢复执行器")
	}
}

func TestRobotStartupKeepsDmFeedbackAlive(t *testing.T) {
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(startupSource(t)))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotStartup(loaded)
	start := strings.Index(text, "inline void service(Robot& robot)")
	if start < 0 {
		t.Fatal("启动代码缺少 service")
	}
	end := strings.Index(text[start:], "template <typename Online>")
	if end < 0 {
		t.Fatal("启动代码缺少 wait_until")
	}
	service := text[start : start+end]
	zero := strings.Index(service, "(void)robot.dm10_.command_torque(0.0F);")
	update := strings.Index(service, "robot.update();")
	if zero < 0 || update < 0 || zero > update {
		t.Error("service 应先补零命令再推进设备，DM 才会应答")
	}
}

func TestRobotStartupOnlyWaitsActuatorsByDefault(t *testing.T) {
	loaded, err := Parse(".", "robot.yaml", "robot", []byte(robotSource(t)))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	text := RenderRobotStartup(loaded)
	for _, unexpected := range []string{
		"if (!wait_imu(robot))",
		"if (!wait_referee(robot))",
		"if (!wait_remote(robot))",
	} {
		if strings.Contains(text, unexpected) {
			t.Errorf("默认启动不应等待非执行器 %q", unexpected)
		}
	}
}

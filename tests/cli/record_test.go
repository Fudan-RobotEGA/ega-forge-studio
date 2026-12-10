package commands

import (
	"encoding/binary"
	"math"
	"strconv"
	"testing"
	"time"

	"egaforge/studio/src/core/config"
	"egaforge/studio/src/core/protocol"
	"egaforge/studio/src/core/session"
)

// 与 robot.yaml 同构的字段集合：无符号序号、位掩码、浮点、有符号整数。
func testTelemetryFields() []config.TelemetryField {
	return []config.TelemetryField{
		{Name: "tick", TypeName: "uint16", Units: "tick", HasUnits: true},
		{Name: "flags", TypeName: "uint8", Units: "bitmask", HasUnits: true},
		{Name: "value", TypeName: "float32", Units: "dps", HasUnits: true},
		{Name: "count", TypeName: "int16"},
	}
}

func buildTestPayload(tick uint16, flags uint8, value float32, count int16) []byte {
	payload := make([]byte, 9)
	binary.LittleEndian.PutUint16(payload[0:], tick)
	payload[2] = flags
	binary.LittleEndian.PutUint32(payload[3:], math.Float32bits(value))
	binary.LittleEndian.PutUint16(payload[7:], uint16(count))
	return payload
}

func mustFloat(t *testing.T, text string) float64 {
	t.Helper()
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		t.Fatalf("解析 %q 失败: %v", text, err)
	}
	return value
}

func TestFormatTelemetryRow(t *testing.T) {
	fields := testTelemetryFields()
	payload := buildTestPayload(0x1234, 5, 1.5, -300)
	if size := session.TelemetryPayloadSize(fields); size != len(payload) {
		t.Fatalf("载荷长度 %d, 期望 %d", len(payload), size)
	}

	values := session.DecodeTelemetryFields(fields, payload)
	if values == nil {
		t.Fatal("解码失败")
	}
	row := formatTelemetryRow(123456, 789, fields, values)
	if len(row) != len(fields)+2 {
		t.Fatalf("列数 %d, 期望 %d", len(row), len(fields)+2)
	}
	if row[0] != "123456" || row[1] != "789" {
		t.Errorf("设备时间或主机时间列不对: %v", row[:2])
	}
	if row[2] != "4660" || row[3] != "5" {
		t.Errorf("序号或标志列不对: %v", row[2:4])
	}
	if math.Abs(mustFloat(t, row[4])-1.5) > 1e-6 {
		t.Errorf("浮点列 %s, 期望 1.5", row[4])
	}
	if row[5] != "-300" {
		t.Errorf("有符号列 %s, 期望 -300", row[5])
	}
}

// 日志帧不进 CSV，但要回显成「设备时间 [等级] 正文」，供和 CSV 对齐重启点。
func TestFormatLogEcho(t *testing.T) {
	frame := protocol.Frame{MessageID: 0x03, TimeUS: 1234567,
		Payload: []byte("boot reset=iwdg stage=devices\r\n")}
	line := formatLogEcho(frame, "WARN")
	want := "[1.234567 s] [WARN] boot reset=iwdg stage=devices"
	if line != want {
		t.Fatalf("回显 %q, 期望 %q", line, want)
	}
}

func TestSilenceTrackerWarnsOncePerGap(t *testing.T) {
	base := time.Unix(1700000000, 0)
	tracker := newSilenceTracker(time.Second)
	for i := 0; i < 10; i++ {
		tracker.onFrame(base.Add(time.Duration(i) * time.Millisecond))
	}
	// 帧间隔远小于阈值：不告警。
	if message, warn := tracker.onTick(base.Add(50 * time.Millisecond)); warn {
		t.Fatalf("正常帧间隔不应告警: %s", message)
	}
	// 静默 1.5 s：进入静默时告警一次，同一窗口内不再重复。
	message, warn := tracker.onTick(base.Add(1500 * time.Millisecond))
	if !warn || tracker.stalls != 1 || message == "" {
		t.Fatalf("静默 1.5 s 应告警一次, got warn=%v stalls=%d msg=%q",
			warn, tracker.stalls, message)
	}
	if _, again := tracker.onTick(base.Add(2 * time.Second)); again {
		t.Fatal("同一静默窗口内不应重复告警")
	}
	repeat := base.Add(1500*time.Millisecond +
		time.Duration(stallRepeatWindows)*time.Second + time.Millisecond)
	if _, later := tracker.onTick(repeat); !later {
		t.Fatal("静默超过重复窗口后应再次提醒")
	}
	// 恢复：该段静默计入累计。
	resumed, ok := tracker.onFrame(base.Add(13 * time.Second))
	want := 13*time.Second - 9*time.Millisecond
	if !ok || resumed != want {
		t.Fatalf("恢复时长 %v, 期望 %v", resumed, want)
	}
	if tracker.total != resumed {
		t.Fatalf("累计静默 %v, 期望 %v", tracker.total, resumed)
	}
}

func TestRebootStatsDetectsResetGap(t *testing.T) {
	var stats rebootStats
	if gap, rebooted := stats.observe(1_000_000, 1_000_000); rebooted || gap != 0 {
		t.Fatalf("首帧不应算重启, gap=%v", gap)
	}
	if _, rebooted := stats.observe(2_000_000, 2_000_000); rebooted {
		t.Fatal("设备时间递增时不应算重启")
	}
	// 设备时间从 2.0 s 回到 0.3 s，主机侧却过了 3.3 s：这是看门狗量级的空窗。
	gap, rebooted := stats.observe(300_000, 5_300_000)
	if !rebooted {
		t.Fatal("设备时间回退应判为重启")
	}
	want := 3300 * time.Millisecond
	if gap != want {
		t.Fatalf("空窗 %v, 期望 %v", gap, want)
	}
	if stats.count != 1 || stats.total != want || stats.max != want {
		t.Fatalf("统计 count=%d total=%v max=%v", stats.count, stats.total, stats.max)
	}
	// 第二次重启的空窗更短，最长值保持不变。
	if gap, rebooted := stats.observe(100_000, 5_700_000); !rebooted || gap != 400*time.Millisecond {
		t.Fatalf("第二次空窗 %v, rebooted=%v", gap, rebooted)
	}
	if stats.count != 2 || stats.max != want {
		t.Fatalf("统计 count=%d max=%v", stats.count, stats.max)
	}
}

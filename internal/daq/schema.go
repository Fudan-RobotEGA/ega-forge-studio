package daq

import (
	"encoding/binary"
	"fmt"
	"math"
)

// Kind 标识样本承载的物理量，决定 Host 用哪套分析器。
type Kind uint8

const (
	// KindIMU 是原始计数加 VQF 欧拉角。
	KindIMU Kind = iota + 1
	// KindMotor 是单个电机的参考、反馈与状态位。
	KindMotor
)

// String 返回样本类型名。
func (k Kind) String() string {
	switch k {
	case KindIMU:
		return "imu"
	case KindMotor:
		return "motor"
	default:
		return fmt.Sprintf("kind(%d)", uint8(k))
	}
}

// Schema 描述一种块载荷的样本布局。
type Schema struct {
	ID         uint16
	Name       string
	Kind       Kind
	SampleSize int
	Fields     []string
}

// IMU 是惯性样本：原始计数加 VQF 欧拉角，共 32 字节。
// 原始计数保留下来，主机才能自己换算、统计噪声和饱和，不受固件标定影响。
var IMU = Schema{
	ID:         1,
	Name:       "imu",
	Kind:       KindIMU,
	SampleSize: 32,
	Fields: []string{"t_us", "accel_raw", "gyro_raw", "temp", "flags",
		"roll", "pitch", "yaw"},
}

// MOTOR 是单电机样本：参考、位置、速度、反馈与状态，共 24 字节。
// 位置与速度都是输出轴（减速箱后）量；DJI 的反馈是电流 A，达妙的反馈是力矩 N·m。
var MOTOR = Schema{
	ID:         2,
	Name:       "motor",
	Kind:       KindMotor,
	SampleSize: 24,
	Fields: []string{"t_us", "command", "position_rad", "velocity_rad_s",
		"feedback", "state"},
}

var schemas = []Schema{IMU, MOTOR}

// Schemas 按编号顺序返回已知样本布局。
func Schemas() []Schema {
	return append([]Schema(nil), schemas...)
}

// LookupSchema 按编号查找样本布局。
func LookupSchema(id uint16) (Schema, bool) {
	for _, schema := range schemas {
		if schema.ID == id {
			return schema, true
		}
	}
	return Schema{}, false
}

// IMU 样本的标志位，与固件 sampler 一致。
const (
	// IMUFlagSensorValid 表示本次读取拿到了新数据。
	IMUFlagSensorValid uint16 = 0x0001
	// IMUFlagEstimateValid 表示 VQF 已收敛出可用姿态。
	IMUFlagEstimateValid uint16 = 0x0002
	// IMUFlagRestDetected 表示 VQF 判定当前静止。
	IMUFlagRestDetected uint16 = 0x0004
	// IMUFlagNormError 表示四元数模长偏离 1 超过 1e-3。
	IMUFlagNormError uint16 = 0x0008
)

// IMUSample 是一个 imu 样本。
type IMUSample struct {
	TimeUS    uint32
	AccelRaw  [3]int16
	GyroRaw   [3]int16
	TempCenti int16
	Flags     uint16
	Roll      float32
	Pitch     float32
	Yaw       float32
}

// DecodeIMU 把块载荷切分成 imu 样本；长度不是样本整数倍时报错。
func DecodeIMU(payload []byte) ([]IMUSample, error) {
	if len(payload)%IMU.SampleSize != 0 {
		return nil, fmt.Errorf("imu 载荷 %d 字节不是 %d 的整数倍",
			len(payload), IMU.SampleSize)
	}
	samples := make([]IMUSample, 0, len(payload)/IMU.SampleSize)
	for offset := 0; offset < len(payload); offset += IMU.SampleSize {
		chunk := payload[offset : offset+IMU.SampleSize]
		sample := IMUSample{
			TimeUS:    binary.LittleEndian.Uint32(chunk[0:]),
			TempCenti: int16(binary.LittleEndian.Uint16(chunk[16:])),
			Flags:     binary.LittleEndian.Uint16(chunk[18:]),
			Roll:      math.Float32frombits(binary.LittleEndian.Uint32(chunk[20:])),
			Pitch:     math.Float32frombits(binary.LittleEndian.Uint32(chunk[24:])),
			Yaw:       math.Float32frombits(binary.LittleEndian.Uint32(chunk[28:])),
		}
		for axis := 0; axis < 3; axis++ {
			sample.AccelRaw[axis] = int16(binary.LittleEndian.Uint16(chunk[4+axis*2:]))
			sample.GyroRaw[axis] = int16(binary.LittleEndian.Uint16(chunk[10+axis*2:]))
		}
		samples = append(samples, sample)
	}
	return samples, nil
}

// AccelScale 返回 BMI088 加速度量程码对应的每 LSB 物理量，单位 m/s²。
// 未知量程码按 ±6 g 处理，与固件当前配置一致。
func AccelScale(code uint8) float32 {
	ranges := [...]float32{3, 6, 12, 24}
	selected := float32(0)
	if int(code) < len(ranges) {
		selected = ranges[code]
	}
	if selected == 0 {
		selected = 6
	}
	return selected * 9.80665 / 32768
}

// GyroScale 返回 BMI088 陀螺量程码对应的每 LSB 物理量，单位 rad/s。
// 未知量程码按 ±2000 °/s 处理。
func GyroScale(code uint8) float32 {
	ranges := [...]float32{2000, 1000, 500, 250, 125}
	selected := float32(0)
	if int(code) < len(ranges) {
		selected = ranges[code]
	}
	if selected == 0 {
		selected = 2000
	}
	return selected * (float32(math.Pi) / 180) / 32768
}

// MotorSample 是一个 motor 样本。
type MotorSample struct {
	TimeUS       uint32
	Command      float32
	PositionRad  float32
	VelocityRadS float32
	Feedback     float32
	State        uint16
}

// 电机样本的状态位，与固件 MotorRig 一致。
const (
	// MotorStateOnline 表示采样时刻收到了该槽位的反馈。
	MotorStateOnline uint16 = 0x0001
	// MotorStateEffortTrip 表示实测电流或力矩越过硬停阈值。
	MotorStateEffortTrip uint16 = 0x0002
	// MotorStateThermalTrip 表示实测温度越过硬停阈值。
	MotorStateThermalTrip uint16 = 0x0004
	// MotorStateSendFailed 表示该周期 CAN 命令没有成功入队。
	MotorStateSendFailed uint16 = 0x0008
)

// DecodeMotor 把块载荷切分成 motor 样本。
func DecodeMotor(payload []byte) ([]MotorSample, error) {
	if len(payload)%MOTOR.SampleSize != 0 {
		return nil, fmt.Errorf("motor 载荷 %d 字节不是 %d 的整数倍",
			len(payload), MOTOR.SampleSize)
	}
	samples := make([]MotorSample, 0, len(payload)/MOTOR.SampleSize)
	for offset := 0; offset < len(payload); offset += MOTOR.SampleSize {
		chunk := payload[offset : offset+MOTOR.SampleSize]
		samples = append(samples, MotorSample{
			TimeUS:       binary.LittleEndian.Uint32(chunk[0:]),
			Command:      math.Float32frombits(binary.LittleEndian.Uint32(chunk[4:])),
			PositionRad:  math.Float32frombits(binary.LittleEndian.Uint32(chunk[8:])),
			VelocityRadS: math.Float32frombits(binary.LittleEndian.Uint32(chunk[12:])),
			Feedback:     math.Float32frombits(binary.LittleEndian.Uint32(chunk[16:])),
			State:        binary.LittleEndian.Uint16(chunk[20:]),
		})
	}
	return samples, nil
}

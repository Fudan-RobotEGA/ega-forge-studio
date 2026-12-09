// Package daq 实现 Bench 采集链路的线上帧格式。
//
// 采集链路与 debug 链路完全独立：debug 帧一条消息一帧、走 UART，采集链路
// 按块传输样本、用 seq 空洞和粘滞标记对账丢块。
package daq

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"time"
)

const (
	// Magic 是帧头前两个字节 'D' 'Q' 的小端值。
	Magic uint16 = 0x5144
	// HeaderSize 是固定头长度：magic、type、flags、schema、seq、t_us、载荷长度。
	HeaderSize = 16
	// CRCSize 是尾部 CRC32 长度。
	CRCSize = 4
	// MaxPayload 是单帧载荷上限，保证整帧不超过 256 字节。
	MaxPayload = 236
	// MaxFrame 是单帧总长度上限，与固件 comm::frame_size 一致。
	MaxFrame = HeaderSize + MaxPayload + CRCSize
)

// Type 是帧类型。
type Type uint8

const (
	// TypeHello 是固件身份应答。
	TypeHello Type = 0
	// TypeBlock 是样本块。
	TypeBlock Type = 1
	// TypeEvent 是运行事件。
	TypeEvent Type = 2
	// TypeCommand 是上位机命令。
	TypeCommand Type = 3
)

// String 返回帧类型名。
func (t Type) String() string {
	switch t {
	case TypeHello:
		return "hello"
	case TypeBlock:
		return "block"
	case TypeEvent:
		return "event"
	case TypeCommand:
		return "command"
	default:
		return fmt.Sprintf("type(%d)", uint8(t))
	}
}

// 块标记位。
const (
	// FlagFirst 表示本次运行的第一个块。
	FlagFirst uint8 = 0x01
	// FlagLast 表示本次运行的最后一个块。
	FlagLast uint8 = 0x02
	// FlagDropped 表示此前有样本或块丢失，在整次运行内保持。
	FlagDropped uint8 = 0x04
)

// EventReason 说明事件帧的取值含义。
type EventReason uint8

const (
	// EventRunStart 表示一次运行开始。
	EventRunStart EventReason = 1
	// EventRunStop 表示一次运行结束。
	EventRunStop EventReason = 2
	// EventOverrun 表示采样调度迟到，值为迟到的微秒数。
	EventOverrun EventReason = 3
	// EventSampleDrop 表示读取失败或发送失败，值为丢失的样本数。
	EventSampleDrop EventReason = 4
	// EventCommandError 表示命令参数被拒绝，值为被拒绝的命令字。
	EventCommandError EventReason = 5
)

// String 返回事件原因名。
func (r EventReason) String() string {
	switch r {
	case EventRunStart:
		return "run_start"
	case EventRunStop:
		return "run_stop"
	case EventOverrun:
		return "overrun"
	case EventSampleDrop:
		return "sample_drop"
	case EventCommandError:
		return "command_error"
	default:
		return fmt.Sprintf("reason(%d)", uint8(r))
	}
}

// Command 是上位机命令字。
type Command uint8

const (
	// CommandHello 请求固件身份。
	CommandHello Command = 0
	// CommandStart 启动一次采集。
	CommandStart Command = 1
	// CommandStop 提前结束采集。
	CommandStop Command = 2
	// CommandConfig 下发本次运行的剖面：模式、激励与限幅。
	CommandConfig Command = 3
)

// Frame 是一条采集链路帧。
type Frame struct {
	Type     Type
	Flags    uint8
	SchemaID uint16
	Seq      uint32
	TimeUS   uint32
	Payload  []byte
}

// Encode 把帧序列化为线上字节，附带 CRC32。
func (f Frame) Encode() ([]byte, error) {
	if len(f.Payload) > MaxPayload {
		return nil, fmt.Errorf("载荷 %d 字节超过上限 %d", len(f.Payload), MaxPayload)
	}
	buffer := make([]byte, HeaderSize+len(f.Payload)+CRCSize)
	binary.LittleEndian.PutUint16(buffer[0:], Magic)
	buffer[2] = byte(f.Type)
	buffer[3] = f.Flags
	binary.LittleEndian.PutUint16(buffer[4:], f.SchemaID)
	binary.LittleEndian.PutUint32(buffer[6:], f.Seq)
	binary.LittleEndian.PutUint32(buffer[10:], f.TimeUS)
	binary.LittleEndian.PutUint16(buffer[14:], uint16(len(f.Payload)))
	copy(buffer[HeaderSize:], f.Payload)
	end := HeaderSize + len(f.Payload)
	binary.LittleEndian.PutUint32(buffer[end:], crc32.ChecksumIEEE(buffer[:end]))
	return buffer, nil
}

// Reader 从字节流中切出完整帧；magic 或 CRC 不匹配时前移一个字节重新同步。
type Reader struct {
	buffer []byte
}

// Push 追加收到的字节。
func (r *Reader) Push(data []byte) {
	r.buffer = append(r.buffer, data...)
}

// Next 取出下一条完整帧；数据不足时返回 false。
func (r *Reader) Next() (Frame, bool) {
	for {
		if len(r.buffer) < HeaderSize {
			return Frame{}, false
		}
		if binary.LittleEndian.Uint16(r.buffer) != Magic {
			r.buffer = r.buffer[1:]
			continue
		}
		size := int(binary.LittleEndian.Uint16(r.buffer[14:]))
		if size > MaxPayload {
			r.buffer = r.buffer[1:]
			continue
		}
		end := HeaderSize + size
		if len(r.buffer) < end+CRCSize {
			if index := bytes.Index(r.buffer[1:], []byte{'D', 'Q'}); index >= 0 {
				r.buffer = r.buffer[index+1:]
				continue
			}
			return Frame{}, false
		}
		if crc32.ChecksumIEEE(r.buffer[:end]) != binary.LittleEndian.Uint32(r.buffer[end:]) {
			r.buffer = r.buffer[1:]
			continue
		}
		frame := Frame{
			Type:     Type(r.buffer[2]),
			Flags:    r.buffer[3],
			SchemaID: binary.LittleEndian.Uint16(r.buffer[4:]),
			Seq:      binary.LittleEndian.Uint32(r.buffer[6:]),
			TimeUS:   binary.LittleEndian.Uint32(r.buffer[10:]),
			Payload:  append([]byte(nil), r.buffer[HeaderSize:end]...),
		}
		r.buffer = r.buffer[end+CRCSize:]
		return frame, true
	}
}

// HelloPayloadSize 是 hello 应答的载荷长度。
const HelloPayloadSize = 14

// Hello 是固件对 hello 命令的应答。
type Hello struct {
	FirmwareVersion uint32
	SchemaMask      uint32
	BlockBytes      uint16
	MaxRateHz       uint16
	// AccelRangeCode 与 GyroRangeCode 是 BMI088 当前量程码；主机据此把
	// 原始计数换算成 m/s² 与 rad/s，换芯片或量程时不必改 Host。
	AccelRangeCode uint8
	GyroRangeCode  uint8
}

// DecodeHello 解析 hello 应答。
func DecodeHello(payload []byte) (Hello, error) {
	if len(payload) != HelloPayloadSize {
		return Hello{}, fmt.Errorf("hello 载荷 %d 字节，期望 %d：固件与 Host 协议版本不一致，请重新烧录 Bench 固件或升级 ega", len(payload), HelloPayloadSize)
	}
	return Hello{
		FirmwareVersion: binary.LittleEndian.Uint32(payload[0:]),
		SchemaMask:      binary.LittleEndian.Uint32(payload[4:]),
		BlockBytes:      binary.LittleEndian.Uint16(payload[8:]),
		MaxRateHz:       binary.LittleEndian.Uint16(payload[10:]),
		AccelRangeCode:  payload[12],
		GyroRangeCode:   payload[13],
	}, nil
}

// Version 把版本号格式化为 major.minor.patch。
func (h Hello) Version() string {
	return fmt.Sprintf("%d.%d.%d", h.FirmwareVersion>>16, h.FirmwareVersion>>8&0xff, h.FirmwareVersion&0xff)
}

// Supports 报告固件是否支持某个 schema 编号。
func (h Hello) Supports(schemaID uint16) bool {
	if schemaID == 0 || schemaID > 32 {
		return false
	}
	return h.SchemaMask&(1<<(schemaID-1)) != 0
}

// EventPayloadSize 是事件帧的载荷长度。
const EventPayloadSize = 5

// Event 是解码后的事件帧。
type Event struct {
	Reason EventReason
	Value  uint32
}

// DecodeEvent 解析事件载荷。
func DecodeEvent(payload []byte) (Event, error) {
	if len(payload) != EventPayloadSize {
		return Event{}, fmt.Errorf("event 载荷 %d 字节，期望 %d", len(payload), EventPayloadSize)
	}
	return Event{
		Reason: EventReason(payload[0]),
		Value:  binary.LittleEndian.Uint32(payload[1:]),
	}, nil
}

// HelloCommand 返回请求固件身份的命令帧。
func HelloCommand(seq uint32) Frame {
	return Frame{Type: TypeCommand, Seq: seq, Payload: []byte{byte(CommandHello)}}
}

// StopCommand 返回提前结束采集的命令帧。
func StopCommand(seq uint32) Frame {
	return Frame{Type: TypeCommand, Seq: seq, Payload: []byte{byte(CommandStop)}}
}

// Profile 是一次运行的剖面，决定固件按开环还是闭环方式工作。
// 只用于 motor 类 schema；imu 采集下发零值剖面。
type Profile struct {
	Mode     uint8 `json:"mode"`
	Waveform uint8 `json:"waveform"`
	// MotorType 选择电机家族：0 DJI 电流指令，1 达妙 MIT。
	MotorType   uint8   `json:"motor_type"`
	Amplitude   float32 `json:"amplitude"`
	FrequencyHz float32 `json:"frequency_hz"`
	Offset      float32 `json:"offset"`
	Phase       float32 `json:"phase"`
	KP          float32 `json:"kp"`
	KI          float32 `json:"ki"`
	KD          float32 `json:"kd"`
	OutputLimit float32 `json:"output_limit"`
	MotorBus    uint8   `json:"motor_bus"`
	MotorSlot   uint8   `json:"motor_slot"`
	MotorRxID   uint16  `json:"motor_rx_id"`
}

// ProfilePayloadSize 是 config 命令的载荷长度：命令字 1 字节加剖面 40 字节。
const ProfilePayloadSize = 41

// ConfigCommand 返回下发运行剖面的命令帧。
func ConfigCommand(seq uint32, profile Profile) Frame {
	payload := make([]byte, ProfilePayloadSize)
	payload[0] = byte(CommandConfig)
	payload[1] = profile.Mode
	payload[2] = profile.Waveform
	payload[3] = profile.MotorType
	// payload[4] 保留，写 0。
	values := []float32{
		profile.Amplitude, profile.FrequencyHz, profile.Offset, profile.Phase,
		profile.KP, profile.KI, profile.KD, profile.OutputLimit,
	}
	for index, value := range values {
		binary.LittleEndian.PutUint32(payload[5+index*4:], math.Float32bits(value))
	}
	payload[37] = profile.MotorBus
	payload[38] = profile.MotorSlot
	binary.LittleEndian.PutUint16(payload[39:], profile.MotorRxID)
	return Frame{Type: TypeCommand, Seq: seq, Payload: payload}
}

// StartPayloadSize 是 start 命令的载荷长度。
const StartPayloadSize = 8

// StartCommand 返回启动采集的命令帧。
func StartCommand(seq uint32, schemaID uint16, rateHz uint16, duration time.Duration) (Frame, error) {
	if schemaID == 0 || schemaID > 32 {
		return Frame{}, errors.New("schema 编号必须在 1 到 32 之间")
	}
	milliseconds := duration / time.Millisecond
	if milliseconds <= 0 || milliseconds > time.Duration(^uint32(0)) {
		return Frame{}, errors.New("采集时长必须在 1 ms 到 4294967295 ms 之间")
	}
	payload := make([]byte, StartPayloadSize)
	payload[0] = byte(CommandStart)
	payload[1] = byte(schemaID)
	binary.LittleEndian.PutUint16(payload[2:], rateHz)
	binary.LittleEndian.PutUint32(payload[4:], uint32(milliseconds))
	return Frame{Type: TypeCommand, Seq: seq, Payload: payload}, nil
}

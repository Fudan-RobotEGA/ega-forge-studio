// Package protocol 实现 EGA Debug 二进制帧的编解码。
//
// 本实现与旧 TypeScript 版（已随 _tools/host 删除）protocol.ts 逐字节对齐：帧格式为
//
//	魔数 e7 a5 | 消息 ID | 序号 | 载荷长度 | 设备时间(8, LE) | 载荷 | CRC16(LE)
//
// CRC 覆盖“消息 ID”到载荷末尾的全部字节，多项式为 0x8408（反射），初值 0xffff。
// 修改本文件时必须与 TS 实现和 tests/data/golden 基线保持一致。
package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
)

// Magic 是每个 Debug 帧的起始标记。
var Magic = [2]byte{0xe7, 0xa5}

const (
	// MaxPayloadSize 是单帧载荷上限，与固件 Debug 发送缓冲一致。
	MaxPayloadSize = 64
	// headerSize 是魔数与头部之和：魔数(2) + 消息 ID(1) + 序号(1) + 长度(1) + 时间(8)。
	headerSize = 13
	// frameOverhead 是完整帧的固定开销：headerSize + CRC(2)。
	frameOverhead = 15
)

// VarTable 操作码。
const (
	VarReadOperation  uint8 = 0
	VarWriteOperation uint8 = 1
	VarReplyOperation uint8 = 0x80
)

// VarType 是 VarTable 的变量类型。
type VarType uint8

// 变量类型取值与固件 VarEntry 的类型编码一致。
const (
	TypeBool VarType = iota
	TypeInt8
	TypeUint8
	TypeInt16
	TypeUint16
	TypeInt32
	TypeUint32
	TypeFloat32
)

// 协议层错误。
var (
	ErrPayloadTooLarge = errors.New("payload cannot exceed 64 bytes")
	ErrNotVarReply     = errors.New("不是有效的变量回复")
	ErrVarReplyOp      = errors.New("变量回复操作码无效")
)

// Frame 是一条 Debug 消息。
type Frame struct {
	MessageID uint8
	Sequence  uint8
	TimeUS    uint64
	Payload   []byte
}

// CRC16 计算 EGA Debug 帧的校验和。
func CRC16(data []byte) uint16 {
	crc := uint16(0xffff)
	for _, value := range data {
		crc ^= uint16(value)
		for bit := 0; bit < 8; bit++ {
			if crc&1 != 0 {
				crc = (crc >> 1) ^ 0x8408
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

// Encode 把一条消息编码为完整帧。
func Encode(frame Frame) ([]byte, error) {
	if len(frame.Payload) > MaxPayloadSize {
		return nil, ErrPayloadTooLarge
	}
	body := make([]byte, 11+len(frame.Payload))
	body[0] = frame.MessageID
	body[1] = frame.Sequence
	body[2] = uint8(len(frame.Payload))
	binary.LittleEndian.PutUint64(body[3:], frame.TimeUS)
	copy(body[11:], frame.Payload)

	out := make([]byte, len(body)+4)
	out[0] = Magic[0]
	out[1] = Magic[1]
	copy(out[2:], body)
	binary.LittleEndian.PutUint16(out[len(out)-2:], CRC16(body))
	return out, nil
}

// StreamParser 从字节流中切出完整帧，容忍分片与脏字节。
type StreamParser struct {
	buffer     []byte
	ErrorCount int
}

// Reset 丢弃缓冲与错误计数之外的状态。
func (parser *StreamParser) Reset() {
	parser.buffer = nil
}

// Feed 追加一段字节流并返回本次可解析出的完整帧。
func (parser *StreamParser) Feed(data []byte) []Frame {
	parser.buffer = append(parser.buffer, data...)
	frames := make([]Frame, 0, 4)
	for {
		index := bytes.Index(parser.buffer, Magic[:])
		if index < 0 {
			// 保留可能是下一个魔数前半段的最后一个字节。
			if size := len(parser.buffer); size > 0 && parser.buffer[size-1] == Magic[0] {
				parser.buffer = parser.buffer[size-1:]
			} else {
				parser.buffer = parser.buffer[:0]
			}
			break
		}
		if index > 0 {
			parser.buffer = parser.buffer[index:]
		}
		if len(parser.buffer) < headerSize {
			break
		}
		payloadSize := int(parser.buffer[4])
		if payloadSize > MaxPayloadSize {
			parser.ErrorCount++
			parser.buffer = parser.buffer[1:]
			continue
		}
		frameSize := frameOverhead + payloadSize
		if len(parser.buffer) < frameSize {
			break
		}
		candidate := parser.buffer[:frameSize]
		if CRC16(candidate[2:frameSize-2]) != binary.LittleEndian.Uint16(candidate[frameSize-2:]) {
			parser.ErrorCount++
			parser.buffer = parser.buffer[1:]
			continue
		}
		parser.buffer = parser.buffer[frameSize:]
		payload := make([]byte, payloadSize)
		copy(payload, candidate[13:13+payloadSize])
		frames = append(frames, Frame{
			MessageID: candidate[2],
			Sequence:  candidate[3],
			TimeUS:    binary.LittleEndian.Uint64(candidate[5:]),
			Payload:   payload,
		})
	}
	return frames
}

// BuildVarRead 构造变量读请求。
func BuildVarRead(variableID, requestID uint8) Frame {
	return Frame{MessageID: requestID, Payload: []byte{VarReadOperation, variableID}}
}

// BuildVarWrite 构造变量写请求；写入不持久化，也没有固件确认。
func BuildVarWrite(variableID uint8, variableType VarType, value any, requestID uint8) (Frame, error) {
	encoded, err := encodeVarValue(variableType, value)
	if err != nil {
		return Frame{}, err
	}
	payload := []byte{VarWriteOperation, variableID, byte(variableType)}
	payload = append(payload, encoded[:]...)
	return Frame{MessageID: requestID, Payload: payload}, nil
}

// BuildRaw 构造一条只指定消息 ID 与载荷的消息。
func BuildRaw(messageID uint8, payload []byte) Frame {
	return Frame{MessageID: messageID, Payload: payload}
}

// VarReply 是解码后的变量回复。
type VarReply struct {
	Status     uint8
	VariableID uint8
	Type       VarType
	HasType    bool
	Value      any
	TimeUS     uint64
}

// DecodeVarReply 解码变量回复帧。
func DecodeVarReply(frame Frame, replyID uint8) (VarReply, error) {
	if frame.MessageID != replyID || len(frame.Payload) != 8 {
		return VarReply{}, ErrNotVarReply
	}
	payload := frame.Payload
	if payload[0] != VarReplyOperation {
		return VarReply{}, ErrVarReplyOp
	}
	reply := VarReply{Status: payload[1], VariableID: payload[2], TimeUS: frame.TimeUS}
	if reply.Status == 0 {
		reply.Type = VarType(payload[3])
		reply.HasType = true
		switch reply.Type {
		case TypeBool:
			reply.Value = payload[4] != 0
		case TypeInt8, TypeInt16, TypeInt32:
			reply.Value = int32(binary.LittleEndian.Uint32(payload[4:]))
		case TypeUint8, TypeUint16, TypeUint32:
			reply.Value = binary.LittleEndian.Uint32(payload[4:])
		case TypeFloat32:
			reply.Value = math.Float32frombits(binary.LittleEndian.Uint32(payload[4:]))
		}
	}
	return reply, nil
}

// ParseVarType 把配置里的类型名解析为 VarType。
func ParseVarType(value string) (VarType, error) {
	normalized := strings.ToLower(value)
	normalized = strings.NewReplacer("-", "", "_", "").Replace(normalized)
	types := map[string]VarType{
		"bool":    TypeBool,
		"boolean": TypeBool,
		"int8":    TypeInt8,
		"uint8":   TypeUint8,
		"int16":   TypeInt16,
		"uint16":  TypeUint16,
		"int32":   TypeInt32,
		"uint32":  TypeUint32,
		"float":   TypeFloat32,
		"float32": TypeFloat32,
	}
	parsed, ok := types[normalized]
	if !ok {
		return 0, fmt.Errorf("unsupported variable type: %s", value)
	}
	return parsed, nil
}

func encodeVarValue(variableType VarType, value any) ([4]byte, error) {
	var out [4]byte
	switch variableType {
	case TypeBool:
		flag, ok := value.(bool)
		if !ok {
			return out, errors.New("bool 变量需要 true 或 false")
		}
		if flag {
			binary.LittleEndian.PutUint32(out[:], 1)
		}
	case TypeInt8, TypeInt16, TypeInt32:
		number, err := toInt64(value)
		if err != nil {
			return out, err
		}
		binary.LittleEndian.PutUint32(out[:], uint32(int32(number)))
	case TypeUint8, TypeUint16, TypeUint32:
		number, err := toUint64(value)
		if err != nil {
			return out, err
		}
		binary.LittleEndian.PutUint32(out[:], uint32(number))
	case TypeFloat32:
		number, err := toFloat64(value)
		if err != nil {
			return out, err
		}
		binary.LittleEndian.PutUint32(out[:], math.Float32bits(float32(number)))
	default:
		return out, fmt.Errorf("unsupported variable type: %d", variableType)
	}
	return out, nil
}

func toInt64(value any) (int64, error) {
	switch number := value.(type) {
	case int:
		return int64(number), nil
	case int8:
		return int64(number), nil
	case int16:
		return int64(number), nil
	case int32:
		return int64(number), nil
	case int64:
		return number, nil
	case uint8:
		return int64(number), nil
	case uint16:
		return int64(number), nil
	case uint32:
		return int64(number), nil
	case uint64:
		return int64(number), nil
	case float32:
		return int64(number), nil
	case float64:
		return int64(number), nil
	default:
		return 0, fmt.Errorf("变量值不是数值: %v", value)
	}
}

func toUint64(value any) (uint64, error) {
	switch number := value.(type) {
	case int:
		return uint64(number), nil
	case int8:
		return uint64(number), nil
	case int16:
		return uint64(number), nil
	case int32:
		return uint64(number), nil
	case int64:
		return uint64(number), nil
	case uint8:
		return uint64(number), nil
	case uint16:
		return uint64(number), nil
	case uint32:
		return uint64(number), nil
	case uint64:
		return number, nil
	case float32:
		return uint64(number), nil
	case float64:
		return uint64(number), nil
	default:
		return 0, fmt.Errorf("变量值不是数值: %v", value)
	}
}

func toFloat64(value any) (float64, error) {
	switch number := value.(type) {
	case int:
		return float64(number), nil
	case int8:
		return float64(number), nil
	case int16:
		return float64(number), nil
	case int32:
		return float64(number), nil
	case int64:
		return float64(number), nil
	case uint8:
		return float64(number), nil
	case uint16:
		return float64(number), nil
	case uint32:
		return float64(number), nil
	case uint64:
		return float64(number), nil
	case float32:
		return float64(number), nil
	case float64:
		return number, nil
	default:
		return 0, fmt.Errorf("变量值不是数值: %v", value)
	}
}

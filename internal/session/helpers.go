package session

import (
	"encoding/binary"
	"encoding/hex"
	"math"
	"strings"

	"egaforge/studio/internal/config"
)

var telemetrySizes = map[string]int{
	"int8": 1, "uint8": 1, "int16": 2, "uint16": 2,
	"int32": 4, "uint32": 4, "float32": 4,
}

// decodeTelemetry 按配置的字段顺序解码遥测载荷；长度不符时返回 nil（保持原始帧）。
func decodeTelemetry(cfg *config.Config, payload []byte) []TelemetryValue {
	return DecodeTelemetryFields(cfg.TelemetryFields(), payload)
}

// TelemetryPayloadSize 返回字段顺序编码后的载荷字节数；含未知类型时返回 0。
func TelemetryPayloadSize(fields []config.TelemetryField) int {
	total := 0
	for _, field := range fields {
		size, known := telemetrySizes[field.TypeName]
		if !known {
			return 0
		}
		total += size
	}
	return total
}

// DecodeTelemetryFields 按给定字段顺序解码遥测载荷；长度不符时返回 nil。
func DecodeTelemetryFields(
	fields []config.TelemetryField, payload []byte) []TelemetryValue {
	if len(fields) == 0 {
		return nil
	}
	result := make([]TelemetryValue, 0, len(fields))
	offset := 0
	for _, field := range fields {
		size, known := telemetrySizes[field.TypeName]
		if !known || offset+size > len(payload) {
			return nil
		}
		var value float64
		switch field.TypeName {
		case "int8":
			value = float64(int8(payload[offset]))
		case "uint8":
			value = float64(payload[offset])
		case "int16":
			value = float64(int16(binary.LittleEndian.Uint16(payload[offset:])))
		case "uint16":
			value = float64(binary.LittleEndian.Uint16(payload[offset:]))
		case "int32":
			value = float64(int32(binary.LittleEndian.Uint32(payload[offset:])))
		case "uint32":
			value = float64(binary.LittleEndian.Uint32(payload[offset:]))
		case "float32":
			value = float64(math.Float32frombits(binary.LittleEndian.Uint32(payload[offset:])))
		}
		entry := TelemetryValue{Name: field.Name, Value: value}
		if field.HasUnits {
			entry.Units = field.Units
		}
		result = append(result, entry)
		offset += size
	}
	if offset != len(payload) {
		return nil
	}
	return result
}

// normalizeValue 把协议层的定点值统一成 JSON 友好的类型。
func normalizeValue(value any) any {
	switch typed := value.(type) {
	case int32:
		return float64(typed)
	case uint32:
		return float64(typed)
	case float32:
		return float64(typed)
	default:
		return value
	}
}

func hexString(payload []byte) string {
	return hex.EncodeToString(payload)
}

func trimNul(text string) string {
	return strings.TrimRight(text, "\x00\r\n")
}

func upper(text string) string {
	return strings.ToUpper(text)
}

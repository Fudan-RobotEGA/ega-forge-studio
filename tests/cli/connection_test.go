package utils

import (
	"testing"

	"egaforge/studio/src/core/protocol"
)

func TestParseVariableID(t *testing.T) {
	valid := map[string]uint8{"1": 1, "0x10": 0x10, " 255 ": 0xff, "16": 16}
	for input, want := range valid {
		got, err := ParseVariableID(input)
		if err != nil {
			t.Errorf("%q: 预期可解析，实际报错 %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("%q = %d，期望 %d", input, got, want)
		}
	}
	for _, input := range []string{"0", "256", "-1", "abc", ""} {
		if _, err := ParseVariableID(input); err == nil {
			t.Errorf("%q 应被拒绝", input)
		}
	}
}

func TestParseVariableValue(t *testing.T) {
	if value, err := ParseVariableValue(protocol.TypeBool, "true"); err != nil || value != true {
		t.Errorf("bool true 解析失败: %v %v", value, err)
	}
	if value, err := ParseVariableValue(protocol.TypeBool, "false"); err != nil || value != false {
		t.Errorf("bool false 解析失败: %v %v", value, err)
	}
	if value, err := ParseVariableValue(protocol.TypeFloat32, "1.5"); err != nil || value != float32(1.5) {
		t.Errorf("float32 解析失败: %v %v", value, err)
	}
	if value, err := ParseVariableValue(protocol.TypeInt16, "-2"); err != nil || value != int64(-2) {
		t.Errorf("int16 解析失败: %v %v", value, err)
	}
	if value, err := ParseVariableValue(protocol.TypeUint8, "200"); err != nil || value != uint64(200) {
		t.Errorf("uint8 解析失败: %v %v", value, err)
	}
	for _, raw := range []string{"not-a-number", "", "1.5"} {
		if _, err := ParseVariableValue(protocol.TypeInt32, raw); err == nil {
			t.Errorf("int32 %q 应被拒绝", raw)
		}
	}
	if _, err := ParseVariableValue(protocol.TypeBool, "yes"); err == nil {
		t.Error("bool yes 应被拒绝")
	}
}

func TestParseVariableValueMatchesProtocolEncoding(t *testing.T) {
	value, err := ParseVariableValue(protocol.TypeInt16, "-2")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	frame, err := protocol.BuildVarWrite(9, protocol.TypeInt16, value, 0x60)
	if err != nil {
		t.Fatalf("构造写请求失败: %v", err)
	}
	encoded, err := protocol.Encode(frame)
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	// 与 TypeScript 版逐字节一致：payload 01 09 03 fe ff ff ff
	if len(encoded) != 22 || encoded[13] != 0x01 || encoded[14] != 0x09 || encoded[15] != 0x03 {
		t.Fatalf("帧头不符: %x", encoded)
	}
	if encoded[16] != 0xfe || encoded[17] != 0xff || encoded[18] != 0xff || encoded[19] != 0xff {
		t.Errorf("int16 -2 编码不符: %x", encoded[16:20])
	}
}

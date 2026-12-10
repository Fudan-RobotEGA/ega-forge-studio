package protocol

import (
	"encoding/hex"
	"testing"
)

// 以下基准字节由旧 TypeScript 版（已随 _tools/host 删除）protocol.ts 生成；Go 实现必须逐字节一致。
func TestEncodeMatchesTypeScriptVectors(t *testing.T) {
	raw := BuildRaw(0x70, []byte("ok"))
	raw.Sequence = 5

	cases := []struct {
		name  string
		frame Frame
		want  string
	}{
		{
			name:  "telemetry_3b_seq7",
			frame: Frame{MessageID: 0x40, Sequence: 7, Payload: []byte{1, 2, 3}},
			want:  "e7a54007030000000000000000010203a0d1",
		},
		{
			name: "telemetry_8b_bigtime",
			frame: Frame{
				MessageID: 0x70,
				Sequence:  0xff,
				TimeUS:    1234567890123,
				Payload:   []byte{0x00, 0x00, 0xc0, 0x3f, 0x01, 0x02, 0xff, 0x7f},
			},
			want: "e7a570ff08cb04fb711f0100000000c03f0102ff7f508d",
		},
		{
			name:  "empty_payload",
			frame: Frame{MessageID: 0x21},
			want:  "e7a521000000000000000000003047",
		},
		{
			name:  "raw_0x70_ok",
			frame: raw,
			want:  "e7a570050200000000000000006f6b7cac",
		},
	}
	for _, testCase := range cases {
		encoded, err := Encode(testCase.frame)
		if err != nil {
			t.Fatalf("%s: 编码失败: %v", testCase.name, err)
		}
		if got := hex.EncodeToString(encoded); got != testCase.want {
			t.Errorf("%s: 帧不一致\n got: %s\nwant: %s", testCase.name, got, testCase.want)
		}
	}
}

func TestVarCommandsMatchTypeScriptVectors(t *testing.T) {
	writeFloat, err := BuildVarWrite(5, TypeFloat32, 1.5, 0x60)
	if err != nil {
		t.Fatalf("构造 float 写请求失败: %v", err)
	}
	writeFloat.Sequence = 2
	writeBool, err := BuildVarWrite(3, TypeBool, true, 0x60)
	if err != nil {
		t.Fatalf("构造 bool 写请求失败: %v", err)
	}
	writeBool.Sequence = 3
	writeInt, err := BuildVarWrite(9, TypeInt16, -2, 0x60)
	if err != nil {
		t.Fatalf("构造 int16 写请求失败: %v", err)
	}
	writeInt.Sequence = 4

	read := BuildVarRead(5, 0x60)
	read.Sequence = 1

	cases := []struct {
		name  string
		frame Frame
		want  string
	}{
		{"var_read_5", read, "e7a5600102000000000000000000053f9f"},
		{"var_write_float_1_5", writeFloat, "e7a560020700000000000000000105070000c03fafd8"},
		{"var_write_bool_true", writeBool, "e7a5600307000000000000000001030001000000e3ff"},
		{"var_write_int16_neg2", writeInt, "e7a56004070000000000000000010903feffffff9548"},
	}
	for _, testCase := range cases {
		encoded, err := Encode(testCase.frame)
		if err != nil {
			t.Fatalf("%s: 编码失败: %v", testCase.name, err)
		}
		if got := hex.EncodeToString(encoded); got != testCase.want {
			t.Errorf("%s: 帧不一致\n got: %s\nwant: %s", testCase.name, got, testCase.want)
		}
	}
}

func TestStreamParserSplitFeed(t *testing.T) {
	frame, err := Encode(Frame{MessageID: 0x40, Sequence: 3, Payload: []byte{9, 8}})
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	parser := &StreamParser{}
	if frames := parser.Feed(frame[:5]); len(frames) != 0 {
		t.Fatalf("前半段不应产出帧，实际 %d 帧", len(frames))
	}
	frames := parser.Feed(frame[5:])
	if len(frames) != 1 {
		t.Fatalf("后半段应产出 1 帧，实际 %d 帧", len(frames))
	}
	if frames[0].MessageID != 0x40 || frames[0].Sequence != 3 {
		t.Errorf("帧头不符: %+v", frames[0])
	}
	if len(frames[0].Payload) != 2 || frames[0].Payload[0] != 9 || frames[0].Payload[1] != 8 {
		t.Errorf("payload 不符: %v", frames[0].Payload)
	}
}

func TestStreamParserRejectsBadCRC(t *testing.T) {
	frame, err := Encode(Frame{MessageID: 0x40, Sequence: 1, Payload: []byte{1}})
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	frame[len(frame)-1] ^= 0xff
	parser := &StreamParser{}
	if frames := parser.Feed(frame); len(frames) != 0 {
		t.Fatalf("坏 CRC 不应产出帧，实际 %d 帧", len(frames))
	}
	if parser.ErrorCount != 1 {
		t.Errorf("ErrorCount = %d，期望 1", parser.ErrorCount)
	}
}

func TestStreamParserSkipsLeadingGarbage(t *testing.T) {
	frame, err := Encode(Frame{MessageID: 0x70, Sequence: 4, TimeUS: 99, Payload: []byte{0xaa}})
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	stream := append([]byte{0x00, 0x11, 0x22, 0xe7}, frame...)
	parser := &StreamParser{}
	frames := parser.Feed(stream)
	if len(frames) != 1 {
		t.Fatalf("应跳过前导脏字节并产出 1 帧，实际 %d 帧", len(frames))
	}
	if frames[0].MessageID != 0x70 || frames[0].TimeUS != 99 {
		t.Errorf("帧内容不符: %+v", frames[0])
	}
}

func TestDecodeVarReply(t *testing.T) {
	frame, err := Encode(Frame{
		MessageID: 0x61,
		Sequence:  9,
		TimeUS:    42,
		Payload:   []byte{0x80, 0x00, 0x05, 0x07, 0x00, 0x00, 0xc0, 0x3f},
	})
	if err != nil {
		t.Fatalf("编码失败: %v", err)
	}
	parser := &StreamParser{}
	decoded := parser.Feed(frame)
	if len(decoded) != 1 {
		t.Fatalf("应解析出 1 帧，实际 %d 帧", len(decoded))
	}
	reply, err := DecodeVarReply(decoded[0], 0x61)
	if err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if reply.Status != 0 || reply.VariableID != 5 || !reply.HasType || reply.Type != TypeFloat32 {
		t.Fatalf("回复头部不符: %+v", reply)
	}
	if value, ok := reply.Value.(float32); !ok || value != 1.5 {
		t.Errorf("回复值 = %v，期望 1.5", reply.Value)
	}
	if reply.TimeUS != 42 {
		t.Errorf("TimeUS = %d，期望 42", reply.TimeUS)
	}
}

func TestParseVarType(t *testing.T) {
	cases := map[string]VarType{
		"bool":     TypeBool,
		"BOOLEAN":  TypeBool,
		"uint8":    TypeUint8,
		"float":    TypeFloat32,
		"float-32": TypeFloat32,
		"INT16":    TypeInt16,
		"int_32":   TypeInt32,
	}
	for input, want := range cases {
		got, err := ParseVarType(input)
		if err != nil {
			t.Fatalf("%q: 解析失败: %v", input, err)
		}
		if got != want {
			t.Errorf("%q = %d，期望 %d", input, got, want)
		}
	}
	if _, err := ParseVarType("double"); err == nil {
		t.Error("未知类型应返回错误")
	}
}

func TestPayloadSizeLimits(t *testing.T) {
	if _, err := Encode(Frame{MessageID: 1, Payload: make([]byte, MaxPayloadSize)}); err != nil {
		t.Errorf("64 字节载荷应可编码: %v", err)
	}
	if _, err := Encode(Frame{MessageID: 1, Payload: make([]byte, MaxPayloadSize+1)}); err == nil {
		t.Error("65 字节载荷应被拒绝")
	}
}

package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	robotTargetPath = "../../../tests/data/project/config/targets/robot.yaml"
	testTargetPath  = "../../../tests/data/project/config/targets/test.yaml"
)

func openTestDocument(t *testing.T, path string) *Document {
	t.Helper()
	document, err := OpenDocumentFile(fixtureRoot(t), strings.TrimSuffix(filepath.Base(path), ".yaml"), path)
	if err != nil {
		t.Fatalf("OpenDocumentFile(%s): %v", path, err)
	}
	return document
}

func editValue(t *testing.T, value any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

func mustText(t *testing.T, document *Document) string {
	t.Helper()
	text, err := document.Text()
	if err != nil {
		t.Fatalf("Text: %v", err)
	}
	return text
}

// 没改动时重新编码必须逐字节还原原文件。
func TestDocumentRoundTripIsByteExact(t *testing.T) {
	for _, path := range []string{robotTargetPath, testTargetPath} {
		document := openTestDocument(t, path)
		if got, want := mustText(t, document), document.Original(); got != want {
			t.Errorf("%s 往返不一致", path)
			diffLines(t, want, got, 8)
		}
	}
}

// robotHostNumber 读取仓库 robot.yaml 里的 host 数值项，避免测试写死当前取值。
func robotHostNumber(t *testing.T, key string) float64 {
	t.Helper()
	loaded, err := Load(fixtureRoot(t), "robot")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	value, ok := loaded.Host().Get(key)
	if !ok {
		t.Fatalf("robot.yaml 缺少 host.%s", key)
	}
	switch typed := value.(type) {
	case int64:
		return float64(typed)
	case float64:
		return typed
	default:
		t.Fatalf("host.%s 不是数值: %T", key, value)
		return 0
	}
}

// 语义没有变化的值不能被改写：0x200 不能变成 512。
func TestDocumentKeepsStylesForUnchangedValues(t *testing.T) {
	document := openTestDocument(t, robotTargetPath)
	before := mustText(t, document)
	baudrate := robotHostNumber(t, "baudrate")
	if err := document.Apply([]Edit{
		{Path: []string{"devices", "wheels", "tx_id"}, Value: editValue(t, 512)},
		{Path: []string{"devices", "wheels", "reversed"}, Value: editValue(t, []bool{false, false, false, false})},
		{Path: []string{"host", "baudrate"}, Value: editValue(t, baudrate)},
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if after := mustText(t, document); after != before {
		t.Errorf("未改值也改动了文本")
		diffLines(t, before, after, 8)
	}
}

// 改值要保留原写法：0x008 改到别的值仍然是 0x 三位十六进制。
func TestDocumentKeepsHexStyleWhenValueChanges(t *testing.T) {
	// tx_id 只有 DM 电机是自由取值；DJI 的控制帧与反馈 ID 绑定，改了就非法。
	source := withDmDevice(t, robotSource(t), "dmprobe")
	document, err := ParseDocument(fixtureRoot(t), "robot", "robot.yaml", []byte(source))
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	if err := document.Apply([]Edit{
		{Path: []string{"devices", "dmprobe", "tx_id"}, Value: editValue(t, 0x2a0)},
		{Path: []string{"debug", "messages", "log_debug"}, Value: editValue(t, 0x11)},
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	text := mustText(t, document)
	for _, want := range []string{"    tx_id: 0x2a0", "    log_debug: 0x11"} {
		if !strings.Contains(text, want) {
			t.Errorf("缺少 %q", want)
		}
	}
	if problems, err := document.Check(); err != nil || len(problems) > 0 {
		t.Errorf("Check: %v %v", problems, err)
	}
}

// 新增设备：整个映射按 JSON 顺序（= 前端序列化顺序）写入，其它设备不受影响。
func TestDocumentAddDevice(t *testing.T) {
	document := openTestDocument(t, robotTargetPath)
	// 手写 JSON 而不是 map：编码器按 JSON 文本顺序落键，界面要的就是这个顺序。
	device := json.RawMessage(`{"type":"dji_motor_group","port":"can3","tx_id":511,"model":"m2006",` +
		`"rx_ids":[517,518],"reversed":[false,true],"reduction_ratio":[1.0,1.0]}`)
	if err := document.Apply([]Edit{{Path: []string{"devices", "claw"}, Value: device}}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	text := mustText(t, document)
	lines := strings.Split(text, "\n")
	start := -1
	for index, line := range lines {
		if line == "  claw:" {
			start = index
			break
		}
	}
	if start < 0 {
		t.Fatalf("没有写入 claw 设备")
	}
	stop := start + 1
	for stop < len(lines) && strings.HasPrefix(lines[stop], "    ") {
		stop++
	}
	block := strings.Join(lines[start:stop], "\n") + "\n"
	want := "  claw:\n    type: dji_motor_group\n    port: can3\n    tx_id: 0x1ff\n    model: m2006\n" +
		"    rx_ids:\n      - 0x205\n      - 0x206\n    reversed:\n      - false\n      - true\n" +
		"    reduction_ratio:\n      - 1.0\n      - 1.0\n"
	if block != want {
		t.Errorf("新增设备排版不对:\nwant %q\ngot  %q", want, block)
	}
	if problems, err := document.Check(); err != nil {
		t.Fatalf("Check: %v", err)
	} else if len(problems) > 0 {
		t.Errorf("新增设备后校验失败: %v", problems)
	}
}

// 保存：revision 不一致必须拒绝，一致才写盘并按原行尾还原。
func TestDocumentSaveGuardsRevision(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "robot.yaml")
	raw, err := os.ReadFile(robotTargetPath)
	if err != nil {
		t.Fatal(err)
	}
	// 仓库里的 yaml 在 Windows 工作区是 CRLF、在 Linux CI 上是 LF；这里统一写成 CRLF，
	// 两种平台上都能验证「保存时按原文件行尾还原」。
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	raw = bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n"))
	if err := os.WriteFile(target, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	document, err := OpenDocumentFile(directory, "robot", target)
	if err != nil {
		t.Fatal(err)
	}
	// 改成一个和当前值不同的波特率，避免仓库取值变化后这里变成空操作。
	newBaudrate := robotHostNumber(t, "baudrate") + 100
	if err := document.Apply([]Edit{{Path: []string{"host", "baudrate"}, Value: editValue(t, newBaudrate)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := document.Save("stale-revision"); !errors.Is(err, ErrConflict) {
		t.Fatalf("期望 ErrConflict，得到 %v", err)
	}
	onDisk, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != string(raw) {
		t.Fatalf("冲突时不应写盘")
	}
	previousRevision := document.Revision()
	revision, err := document.Save(previousRevision)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if revision == "" || revision == previousRevision {
		t.Fatalf("新 revision 不对: %q", revision)
	}
	onDisk, err = os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(onDisk), fmt.Sprintf("baudrate: %d", int(newBaudrate))) {
		t.Errorf("没写进新值")
	}
	if !strings.Contains(string(onDisk), "\r\n") {
		t.Errorf("原文件是 CRLF，保存后应保留 CRLF")
	}
	// 保存后同一份文档再次保存不应触发冲突。
	if _, err := document.Save(revision); err != nil {
		t.Fatalf("第二次 Save: %v", err)
	}
}

func diffLines(t *testing.T, want, got string, limit int) {
	t.Helper()
	wantLines := strings.Split(want, "\n")
	gotLines := strings.Split(got, "\n")
	maxLen := len(wantLines)
	if len(gotLines) > maxLen {
		maxLen = len(gotLines)
	}
	shown := 0
	for index := 0; index < maxLen && shown < limit; index++ {
		var a, b string
		if index < len(wantLines) {
			a = wantLines[index]
		}
		if index < len(gotLines) {
			b = gotLines[index]
		}
		if a != b {
			t.Logf("行 %d: want %q got %q", index+1, a, b)
			shown++
		}
	}
}

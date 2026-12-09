package daq

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeLink 模拟采集链路：SendRaw 时按命令回应，把固件帧投到 raw 通道。
type fakeLink struct {
	raw     chan []byte
	errs    chan error
	done    chan struct{}
	writes  [][]byte
	fill    func(command Command)
	pending []Frame
}

func newFakeLink() *fakeLink {
	return &fakeLink{
		raw:  make(chan []byte, 64),
		errs: make(chan error, 4),
		done: make(chan struct{}),
	}
}

func (link *fakeLink) SendRaw(data []byte) error {
	link.writes = append(link.writes, data)
	if len(data) <= HeaderSize {
		return nil
	}
	if link.fill != nil {
		link.fill(Command(data[HeaderSize]))
	}
	// 固件会把已就绪的帧一次发出来；同步推送即可。
	for _, frame := range link.pending {
		encoded, err := frame.Encode()
		if err != nil {
			return err
		}
		link.raw <- encoded
	}
	link.pending = nil
	return nil
}

func (link *fakeLink) Raw() <-chan []byte    { return link.raw }
func (link *fakeLink) Errors() <-chan error  { return link.errs }
func (link *fakeLink) Done() <-chan struct{} { return link.done }

func (link *fakeLink) push(frames ...Frame) { link.pending = append(link.pending, frames...) }

// block 造一个 imu 块，样本时间从 startUS 起每毫秒一个。
func block(seq uint32, flags uint8, samples int, startUS uint32) Frame {
	payload := make([]byte, samples*IMU.SampleSize)
	for index := 0; index < samples; index++ {
		offset := index * IMU.SampleSize
		binary.LittleEndian.PutUint32(payload[offset:], startUS+uint32(index)*1000)
		for axis := 0; axis < 3; axis++ {
			binary.LittleEndian.PutUint16(payload[offset+4+axis*2:], uint16(int16(index*10+axis)))
			binary.LittleEndian.PutUint16(payload[offset+10+axis*2:], uint16(int16(-index*10-axis)))
		}
		binary.LittleEndian.PutUint16(payload[offset+16:], uint16(int16(3150)))
		binary.LittleEndian.PutUint16(payload[offset+18:], uint16(0x0003))
		binary.LittleEndian.PutUint32(payload[offset+20:], math.Float32bits(float32(index)))
		binary.LittleEndian.PutUint32(payload[offset+24:], math.Float32bits(float32(-index)))
		binary.LittleEndian.PutUint32(payload[offset+28:], math.Float32bits(float32(index)*2))
	}
	return Frame{
		Type:     TypeBlock,
		Flags:    flags,
		SchemaID: IMU.ID,
		Seq:      seq,
		TimeUS:   startUS,
		Payload:  payload,
	}
}

func eventFrame(reason EventReason, value uint32) Frame {
	payload := make([]byte, EventPayloadSize)
	payload[0] = byte(reason)
	binary.LittleEndian.PutUint32(payload[1:], value)
	return Frame{Type: TypeEvent, SchemaID: IMU.ID, Payload: payload}
}

func helloFrame() Frame {
	payload := make([]byte, HelloPayloadSize)
	binary.LittleEndian.PutUint32(payload[0:], 0x00020100)
	binary.LittleEndian.PutUint32(payload[4:], 1)
	binary.LittleEndian.PutUint16(payload[8:], MaxPayload)
	binary.LittleEndian.PutUint16(payload[10:], 1000)
	payload[12] = 1
	payload[13] = 0
	return Frame{Type: TypeHello, SchemaID: IMU.ID, Payload: payload}
}

func TestFrameRoundTrip(t *testing.T) {
	frame := Frame{
		Type:     TypeBlock,
		Flags:    FlagFirst | FlagDropped,
		SchemaID: IMU.ID,
		Seq:      0x01020304,
		TimeUS:   0x05060708,
		Payload:  []byte{1, 2, 3, 4},
	}
	encoded, err := frame.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	reader := &Reader{}
	reader.Push(encoded)
	decoded, ready := reader.Next()
	if !ready {
		t.Fatal("帧没有解析出来")
	}
	if decoded.Type != frame.Type || decoded.Flags != frame.Flags ||
		decoded.SchemaID != frame.SchemaID || decoded.Seq != frame.Seq ||
		decoded.TimeUS != frame.TimeUS {
		t.Fatalf("头字段不一致: %+v", decoded)
	}
	if !bytes.Equal(decoded.Payload, frame.Payload) {
		t.Fatalf("载荷不一致: %v", decoded.Payload)
	}
}

func TestReaderResyncsAfterGarbage(t *testing.T) {
	encoded, err := block(7, 0, 2, 1000).Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	reader := &Reader{}
	reader.Push([]byte{0x00, 0xff, 0x51, 0x00})
	reader.Push(encoded)
	frame, ready := reader.Next()
	if !ready {
		t.Fatal("垃圾字节后没有重新同步")
	}
	if frame.Seq != 7 {
		t.Fatalf("序号 = %d，期望 7", frame.Seq)
	}
}

func TestCaptureWritesBlocksAndMeta(t *testing.T) {
	dir := t.TempDir()
	link := newFakeLink()
	link.fill = func(command Command) {
		switch command {
		case CommandHello:
			link.push(helloFrame())
		case CommandStart:
			link.push(block(1, FlagFirst, 7, 0))
			link.push(block(2, 0, 7, 7000))
			link.push(eventFrame(EventRunStop, 14))
		}
	}

	meta, err := Capture(link, CaptureOptions{
		Dir:      dir,
		SchemaID: IMU.ID,
		RateHz:   1000,
		Duration: 5 * time.Second,
		Grace:    50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if meta.Blocks != 2 || meta.Samples != 14 {
		t.Fatalf("块 %d 样本 %d，期望 2/14", meta.Blocks, meta.Samples)
	}
	if !meta.Completed || meta.TimedOut {
		t.Fatalf("收尾状态不对: completed=%v timed_out=%v",
			meta.Completed, meta.TimedOut)
	}
	if meta.FirmwareVersion != "2.1.0" {
		t.Fatalf("固件版本 = %q", meta.FirmwareVersion)
	}

	reloaded, err := LoadMeta(dir)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if reloaded.Blocks != 2 || reloaded.Schema != IMU.Name {
		t.Fatalf("meta 回读不一致: %+v", reloaded)
	}

	summary, err := InspectLog(filepath.Join(dir, LogName), 3)
	if err != nil {
		t.Fatalf("InspectLog: %v", err)
	}
	if summary.Blocks != 2 || summary.Samples != 14 {
		t.Fatalf("回放统计不一致: %+v", summary)
	}
	if summary.FirstSeq != 1 || summary.LastSeq != 2 || summary.MissingFrames != 0 {
		t.Fatalf("序号统计不一致: %+v", summary)
	}
	if len(summary.Head) != 3 || len(summary.Events) != 1 {
		t.Fatalf("head/事件数量不对: %d/%d", len(summary.Head), len(summary.Events))
	}
	if summary.Events[0].Reason != "run_stop" {
		t.Fatalf("事件 = %q", summary.Events[0].Reason)
	}
}

func TestInspectCountsMissingFrames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LogName)
	recorder, err := CreateRecorder(path)
	if err != nil {
		t.Fatalf("CreateRecorder: %v", err)
	}
	for _, frame := range []Frame{
		block(1, FlagFirst, 7, 0),
		block(4, FlagDropped, 7, 21000),
		eventFrame(EventSampleDrop, 2),
	} {
		if err := recorder.Write(frame); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	if err := recorder.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	summary, err := InspectLog(path, 0)
	if err != nil {
		t.Fatalf("InspectLog: %v", err)
	}
	if summary.MissingFrames != 2 {
		t.Fatalf("丢块 = %d，期望 2", summary.MissingFrames)
	}
	if summary.StickyBlocks != 1 {
		t.Fatalf("粘滞块 = %d，期望 1", summary.StickyBlocks)
	}
}

func TestInspectRejectsForeignFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, LogName)
	if err := os.WriteFile(path, []byte("not an ega log"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := InspectLog(path, 0); err == nil {
		t.Fatal("非采集文件应当报错")
	}
}

func TestCaptureTimesOutWhenFirmwareStaysSilent(t *testing.T) {
	dir := t.TempDir()
	link := newFakeLink()
	link.fill = func(command Command) {
		switch command {
		case CommandHello:
			link.push(helloFrame())
		case CommandStart:
			link.push(block(1, FlagFirst, 7, 0))
		}
	}
	meta, err := Capture(link, CaptureOptions{
		Dir:      dir,
		SchemaID: IMU.ID,
		RateHz:   1000,
		Duration: 5 * time.Millisecond,
		Grace:    10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if !meta.TimedOut || meta.Completed {
		t.Fatalf("超时状态不对: completed=%v timed_out=%v",
			meta.Completed, meta.TimedOut)
	}
	if meta.Blocks != 1 {
		t.Fatalf("块 = %d，期望 1", meta.Blocks)
	}
	// 超时后必须补发 stop，否则固件会一直采下去。
	sentStop := false
	for _, write := range link.writes {
		if len(write) > HeaderSize && Command(write[HeaderSize]) == CommandStop {
			sentStop = true
		}
	}
	if !sentStop {
		t.Fatal("超时后没有发送 stop")
	}
}

func TestCaptureRejectsUnsupportedSchema(t *testing.T) {
	dir := t.TempDir()
	link := newFakeLink()
	link.fill = func(command Command) {
		if command == CommandHello {
			link.push(helloFrame())
		}
	}
	_, err := Capture(link, CaptureOptions{
		Dir:      dir,
		SchemaID: 9,
		RateHz:   1000,
		Duration: time.Second,
	})
	if err == nil {
		t.Fatal("不支持的 schema 应当报错")
	}
}

func TestDecodeIMUSample(t *testing.T) {
	frame := block(1, 0, 1, 1234)
	samples, err := DecodeIMU(frame.Payload)
	if err != nil {
		t.Fatalf("DecodeIMU: %v", err)
	}
	if len(samples) != 1 {
		t.Fatalf("样本 = %d", len(samples))
	}
	sample := samples[0]
	if sample.TimeUS != 1234 || sample.AccelRaw[1] != 1 || sample.GyroRaw[0] != 0 {
		t.Fatalf("样本解码不一致: %+v", sample)
	}
	if sample.TempCenti != 3150 || sample.Flags != 0x0003 {
		t.Fatalf("温度或标志位不对: %+v", sample)
	}
	if sample.Roll != 0 || sample.Pitch != 0 || sample.Yaw != 0 {
		t.Fatalf("欧拉角不对: %+v", sample)
	}
	if IMU.SampleSize != 32 {
		t.Fatalf("imu 样本应为 32 字节")
	}
}

// TestCaptureReportsProgress 保证采集在开始后立刻报告一次进度快照。
func TestCaptureReportsProgress(t *testing.T) {
	dir := t.TempDir()
	link := newFakeLink()
	link.fill = func(command Command) {
		switch command {
		case CommandHello:
			link.push(helloFrame())
		case CommandStart:
			link.push(block(1, FlagFirst, 7, 0))
			link.push(eventFrame(EventRunStop, 7))
		}
	}

	var progress []Progress
	_, err := Capture(link, CaptureOptions{
		Dir:      dir,
		SchemaID: IMU.ID,
		RateHz:   1000,
		Duration: 5 * time.Second,
		Grace:    50 * time.Millisecond,
		Progress: func(state Progress) { progress = append(progress, state) },
	})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if len(progress) == 0 {
		t.Fatalf("采集过程中应至少报告一次进度")
	}
	if progress[0].Total != 5*time.Second {
		t.Fatalf("进度里的总时长 = %v，期望 5s", progress[0].Total)
	}
}

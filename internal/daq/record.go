package daq

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// logMagic 标识 .egalog 采集文件，并固定文件格式版本。
var logMagic = [8]byte{'E', 'G', 'A', 'L', 'O', 'G', '0', '1'}

const (
	// LogName 是采集目录里的原始帧文件名。
	LogName = "raw.egalog"
	// MetaName 是采集目录里的元数据文件名。
	MetaName = "meta.json"
)

// ErrLogFormat 表示文件不是 .egalog 采集文件。
var ErrLogFormat = errors.New("不是 .egalog 采集文件")

// Recorder 把收到的帧按原样追加到 .egalog，保留帧头、序号和 CRC。
type Recorder struct {
	file   *os.File
	writer *bufio.Writer
	frames int
	bytes  int64
}

// writableHint 为权限类错误补充一句可执行的建议，避免只剩一句 Access is denied。
func writableHint(err error) string {
	if !errors.Is(err, fs.ErrPermission) {
		return ""
	}
	return "（当前终端可能运行在受限沙箱或低完整性级别下：请换普通终端重试，" +
		"或用 --out 指定一个可写目录，例如 --out build\run）"
}

// EnsureDir 创建采集目录；权限类错误会附带可执行的建议。
func EnsureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建采集目录失败: %w%s", err, writableHint(err))
	}
	return nil
}

// CreateRecorder 新建采集文件并写入文件头。
func CreateRecorder(path string) (*Recorder, error) {
	if err := EnsureDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	file, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("创建采集文件失败: %w", err)
	}
	recorder := &Recorder{file: file, writer: bufio.NewWriterSize(file, 64*1024)}
	if _, err := recorder.writer.Write(logMagic[:]); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("写入采集文件头失败: %w", err)
	}
	return recorder, nil
}

// Write 编码并追加一帧；写入的字节与线上格式一致，回放时可直接重新解析。
func (recorder *Recorder) Write(frame Frame) error {
	encoded, err := frame.Encode()
	if err != nil {
		return err
	}
	if _, err := recorder.writer.Write(encoded); err != nil {
		return fmt.Errorf("写入采集帧失败: %w", err)
	}
	recorder.frames++
	recorder.bytes += int64(len(encoded))
	return nil
}

// Frames 返回已经写入的帧数。
func (recorder *Recorder) Frames() int { return recorder.frames }

// Bytes 返回已经写入的帧字节数，不含文件头。
func (recorder *Recorder) Bytes() int64 { return recorder.bytes }

// Close 刷新缓冲并关闭文件。
func (recorder *Recorder) Close() error {
	flushErr := recorder.writer.Flush()
	closeErr := recorder.file.Close()
	if flushErr != nil {
		return fmt.Errorf("刷新采集文件失败: %w", flushErr)
	}
	return closeErr
}

// ScanLog 逐帧读取 .egalog；visit 返回错误时停止。
func ScanLog(path string, visit func(Frame) error) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("打开采集文件失败: %w", err)
	}
	defer func() { _ = file.Close() }()
	head := make([]byte, len(logMagic))
	if _, err := io.ReadFull(file, head); err != nil {
		return ErrLogFormat
	}
	if string(head) != string(logMagic[:]) {
		return ErrLogFormat
	}
	// Reader.Push 会复制字节，因此可以复用同一个读缓冲。
	reader := &Reader{}
	buffer := make([]byte, 64*1024)
	for {
		count, readErr := file.Read(buffer)
		if count > 0 {
			reader.Push(buffer[:count])
			for {
				frame, ready := reader.Next()
				if !ready {
					break
				}
				if err := visit(frame); err != nil {
					return err
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("读取采集文件失败: %w", readErr)
		}
	}
}

// EventRecord 是采集期间收到的固件事件。
type EventRecord struct {
	Reason string `json:"reason"`
	Value  uint32 `json:"value"`
	AtUS   uint32 `json:"at_us"`
}

// CaptureMeta 是 meta.json 的结构。
type CaptureMeta struct {
	Tool             string        `json:"tool"`
	StartedAt        time.Time     `json:"started_at"`
	FinishedAt       time.Time     `json:"finished_at"`
	FirmwareVersion  string        `json:"firmware_version"`
	SchemaID         uint16        `json:"schema_id"`
	Schema           string        `json:"schema"`
	SampleBytes      int           `json:"sample_bytes"`
	RateHz           uint16        `json:"rate_hz"`
	RequestedMS      int64         `json:"requested_ms"`
	ActualSeconds    float64       `json:"actual_seconds"`
	Blocks           int           `json:"blocks"`
	Samples          int           `json:"samples"`
	Bytes            int64         `json:"bytes"`
	MissingFrames    uint32        `json:"missing_frames"`
	StickyBlocks     int           `json:"sticky_blocks"`
	Overruns         int           `json:"overruns"`
	SampleDropEvents int           `json:"sample_drop_events"`
	DroppedSamples   uint32        `json:"dropped_samples"`
	Completed        bool          `json:"completed"`
	TimedOut         bool          `json:"timed_out"`
	AccelRangeCode   uint8         `json:"accel_range_code"`
	GyroRangeCode    uint8         `json:"gyro_range_code"`
	Profile          *Profile      `json:"profile,omitempty"`
	Events           []EventRecord `json:"events"`
}

// SaveMeta 把元数据写入采集目录。
func SaveMeta(dir string, meta CaptureMeta) error {
	if meta.Events == nil {
		meta.Events = []EventRecord{}
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("编码采集元数据失败: %w", err)
	}
	data = append(data, '\n')
	if err := EnsureDir(dir); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, MetaName), data, 0o644); err != nil {
		return fmt.Errorf("写入采集元数据失败: %w", err)
	}
	return nil
}

// LoadMeta 读取采集目录的元数据。
func LoadMeta(dir string) (CaptureMeta, error) {
	data, err := os.ReadFile(filepath.Join(dir, MetaName))
	if err != nil {
		return CaptureMeta{}, fmt.Errorf("读取采集元数据失败: %w", err)
	}
	var meta CaptureMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return CaptureMeta{}, fmt.Errorf("解析采集元数据失败: %w", err)
	}
	return meta, nil
}

// LogSummary 是一个采集文件的统计结果。
type LogSummary struct {
	SchemaID      uint16
	Schema        string
	SampleBytes   int
	Blocks        int
	Samples       int
	FirstSeq      uint32
	LastSeq       uint32
	MissingFrames uint32
	StickyBlocks  int
	Events        []EventRecord
	FirstUS       uint32
	LastUS        uint32
	HasTime       bool
	Head          []IMUSample
	MotorHead     []MotorSample
}

// InspectLog 统计一个采集文件，并取出开头 head 个样本用于预览。
func InspectLog(path string, head int) (LogSummary, error) {
	summary := LogSummary{Events: []EventRecord{}}
	haveSeq := false
	haveTime := false
	err := ScanLog(path, func(frame Frame) error {
		switch frame.Type {
		case TypeBlock:
			if summary.SchemaID == 0 {
				summary.SchemaID = frame.SchemaID
				if schema, ok := LookupSchema(frame.SchemaID); ok {
					summary.Schema = schema.Name
					summary.SampleBytes = schema.SampleSize
				}
			}
			if summary.SchemaID != frame.SchemaID || summary.SampleBytes == 0 {
				return fmt.Errorf("块 %d 的 schema %d 与采集文件不一致",
					frame.Seq, frame.SchemaID)
			}
			count := len(frame.Payload) / summary.SampleBytes
			if count == 0 {
				return fmt.Errorf("块 %d 载荷 %d 字节装不下一个样本",
					frame.Seq, len(frame.Payload))
			}
			summary.Blocks++
			summary.Samples += count
			if haveSeq {
				expected := summary.LastSeq + 1
				if frame.Seq > expected {
					summary.MissingFrames += frame.Seq - expected
				}
			}
			if !haveSeq || frame.Seq > summary.LastSeq {
				if frame.Flags&FlagDropped != 0 {
					summary.StickyBlocks++
				}
				if !haveSeq {
					summary.FirstSeq = frame.Seq
				}
				summary.LastSeq = frame.Seq
				haveSeq = true
			}
			firstUS := sampleTimeUS(frame.Payload)
			lastUS := sampleTimeUS(frame.Payload[(count-1)*summary.SampleBytes:])
			if !haveTime {
				summary.FirstUS = firstUS
				haveTime = true
			}
			summary.LastUS = lastUS
			summary.HasTime = true
			if len(summary.Head) < head && summary.Schema == IMU.Name {
				samples, err := DecodeIMU(frame.Payload)
				if err != nil {
					return err
				}
				for _, sample := range samples {
					if len(summary.Head) >= head {
						break
					}
					summary.Head = append(summary.Head, sample)
				}
			}
			if len(summary.MotorHead) < head && summary.Schema == MOTOR.Name {
				samples, err := DecodeMotor(frame.Payload)
				if err != nil {
					return err
				}
				for _, sample := range samples {
					if len(summary.MotorHead) >= head {
						break
					}
					summary.MotorHead = append(summary.MotorHead, sample)
				}
			}
		case TypeEvent:
			event, err := DecodeEvent(frame.Payload)
			if err != nil {
				return err
			}
			summary.Events = append(summary.Events, EventRecord{
				Reason: event.Reason.String(),
				Value:  event.Value,
				AtUS:   frame.TimeUS,
			})
		}
		return nil
	})
	if err != nil {
		return summary, err
	}
	return summary, nil
}

// sampleTimeUS 读取样本里的 u32 时间戳。
func sampleTimeUS(data []byte) uint32 {
	if len(data) < 4 {
		return 0
	}
	return uint32(data[0]) | uint32(data[1])<<8 |
		uint32(data[2])<<16 | uint32(data[3])<<24
}

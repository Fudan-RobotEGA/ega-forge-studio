package daq

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

// ToolVersion 是写入 meta.json 的 Host 版本，由 CLI 在构造命令时注入。
var ToolVersion = "dev"

// Link 是采集链路的最小接口；transport.Serial 满足它，测试可用假链路。
type Link interface {
	// SendRaw 直接写入一帧已编码的字节。
	SendRaw(data []byte) error
	// Raw 返回收到的原始字节。
	Raw() <-chan []byte
	// Errors 返回链路错误。
	Errors() <-chan error
	// Done 在链路关闭后关闭。
	Done() <-chan struct{}
}

// CaptureOptions 描述一次采集。
type CaptureOptions struct {
	// Dir 是采集目录；raw.egalog 与 meta.json 都写在这里。
	Dir string
	// SchemaID 是请求的样本布局。
	SchemaID uint16
	// RateHz 是采样率。
	RateHz uint16
	// Duration 是请求的采集时长。
	Duration time.Duration
	// HelloTimeout 是等待 hello 应答的上限。
	HelloTimeout time.Duration
	// Grace 是结束后等待收尾帧的时间，也是第二次 stop 之后的宽限。
	Grace time.Duration
	// Profile 是下发的运行剖面；nil 表示不下发，固件保持默认。
	Profile *Profile
	// Progress 在采集期间被周期性调用，用于打印进度；nil 表示不报告。
	Progress func(Progress)
	// ProgressInterval 是进度回调的最小间隔，默认 200 毫秒。
	ProgressInterval time.Duration
}

// Progress 是一次采集的进度快照。
type Progress struct {
	// Elapsed 是发出 start 之后经过的时间。
	Elapsed time.Duration
	// Total 是请求的采集时长。
	Total time.Duration
	// Samples 与 Blocks 是已经收下的样本数与块数。
	Samples int
	Blocks  int
	// RateHz 是收下的样本数除以已用时间，含握手后的空转。
	RateHz float64
	// MissingFrames 与 DroppedSamples 是已经发现的丢块与丢样。
	MissingFrames  uint32
	DroppedSamples uint32
	// SinceSample 是距上一个样本块的时间；没有样本时等于 Elapsed。
	SinceSample time.Duration
	// TimedOut 表示已经超过请求时长并补发了 stop，正在等收尾。
	TimedOut bool
}

func (options CaptureOptions) withDefaults() CaptureOptions {
	if options.HelloTimeout <= 0 {
		options.HelloTimeout = 2 * time.Second
	}
	if options.Grace <= 0 {
		options.Grace = 2 * time.Second
	}
	if options.ProgressInterval <= 0 {
		options.ProgressInterval = 200 * time.Millisecond
	}
	return options
}

// RequestHello 发送 hello 命令并等待固件应答。
func RequestHello(link Link, timeout time.Duration) (Hello, error) {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	command, err := HelloCommand(1).Encode()
	if err != nil {
		return Hello{}, err
	}
	if err := link.SendRaw(command); err != nil {
		return Hello{}, err
	}
	reader := &Reader{}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case chunk, ok := <-link.Raw():
			if !ok {
				return Hello{}, errors.New("采集链路已关闭")
			}
			reader.Push(chunk)
			for {
				frame, ready := reader.Next()
				if !ready {
					break
				}
				if frame.Type == TypeHello {
					return DecodeHello(frame.Payload)
				}
			}
		case err, ok := <-link.Errors():
			if !ok || err == nil {
				return Hello{}, errors.New("采集链路已关闭")
			}
			return Hello{}, err
		case <-link.Done():
			return Hello{}, errors.New("采集链路已关闭")
		case <-timer.C:
			return Hello{}, errors.New("固件没有回应 hello；确认已烧写 Bench 固件且 --port 正确")
		}
	}
}

// Capture 跑一次采集：握手、启动、把块写入 .egalog，最后写 meta.json。
func Capture(link Link, options CaptureOptions) (CaptureMeta, error) {
	options = options.withDefaults()
	meta := CaptureMeta{
		Tool:        ToolVersion,
		StartedAt:   time.Now().UTC(),
		SchemaID:    options.SchemaID,
		RateHz:      options.RateHz,
		RequestedMS: options.Duration.Milliseconds(),
		Events:      []EventRecord{},
	}
	if options.Dir == "" {
		return meta, errors.New("未指定采集目录")
	}
	if options.Duration <= 0 {
		return meta, errors.New("采集时长必须大于 0")
	}
	schema, known := LookupSchema(options.SchemaID)
	if !known {
		return meta, fmt.Errorf("未知 schema %d", options.SchemaID)
	}
	meta.Schema = schema.Name
	meta.SampleBytes = schema.SampleSize

	hello, err := RequestHello(link, options.HelloTimeout)
	if err != nil {
		return meta, err
	}
	meta.FirmwareVersion = hello.Version()
	meta.AccelRangeCode = hello.AccelRangeCode
	meta.GyroRangeCode = hello.GyroRangeCode
	if !hello.Supports(options.SchemaID) {
		return meta, fmt.Errorf("固件不支持 schema %d（%s）", options.SchemaID, schema.Name)
	}
	if options.RateHz == 0 {
		return meta, errors.New("采样率必须大于 0")
	}
	if hello.MaxRateHz != 0 && options.RateHz > hello.MaxRateHz {
		return meta, fmt.Errorf("采样率 %d Hz 超过固件上限 %d Hz",
			options.RateHz, hello.MaxRateHz)
	}

	recorder, err := CreateRecorder(filepath.Join(options.Dir, LogName))
	if err != nil {
		return meta, err
	}
	if options.Profile != nil {
		meta.Profile = options.Profile
		configFrame, encodeErr := ConfigCommand(2, *options.Profile).Encode()
		if encodeErr != nil {
			_ = recorder.Close()
			return meta, encodeErr
		}
		if sendErr := link.SendRaw(configFrame); sendErr != nil {
			_ = recorder.Close()
			return meta, sendErr
		}
	}
	start, err := StartCommand(3, options.SchemaID, options.RateHz, options.Duration)
	if err != nil {
		_ = recorder.Close()
		return meta, err
	}
	encoded, err := start.Encode()
	if err != nil {
		_ = recorder.Close()
		return meta, err
	}
	if err := link.SendRaw(encoded); err != nil {
		_ = recorder.Close()
		return meta, err
	}

	startedAt := time.Now()
	var progressTicker *time.Ticker
	var progressC <-chan time.Time
	if options.Progress != nil {
		options.Progress(Progress{Total: options.Duration})
		progressTicker = time.NewTicker(options.ProgressInterval)
		defer progressTicker.Stop()
		progressC = progressTicker.C
	}
	lastSampleAt := startedAt

	reader := &Reader{}
	deadline := time.Now().Add(options.Duration + options.Grace)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	stopSent := false
	finished := false
	haveSeq := false
	sawSample := false
	var lastSeq uint32
	var lastUS uint32
	var readErr error
	blocks := 0
	samples := 0

loop:
	for {
		select {
		case chunk, ok := <-link.Raw():
			if !ok {
				readErr = errors.New("采集链路已关闭")
				break loop
			}
			reader.Push(chunk)
			for {
				frame, ready := reader.Next()
				if !ready {
					break
				}
				switch frame.Type {
				case TypeBlock:
					// 载荷装不下整样本说明帧本身坏掉，不是丢块，直接跳过。
					if len(frame.Payload) == 0 ||
						len(frame.Payload)%schema.SampleSize != 0 {
						continue
					}
					count := len(frame.Payload) / schema.SampleSize
					if err := recorder.Write(frame); err != nil {
						readErr = err
						break loop
					}
					blocks++
					samples += count
					if frame.Flags&FlagDropped != 0 {
						meta.StickyBlocks++
					}
					if haveSeq {
						expected := lastSeq + 1
						if frame.Seq > expected {
							meta.MissingFrames += frame.Seq - expected
						}
					}
					if !haveSeq || frame.Seq > lastSeq {
						lastSeq = frame.Seq
						haveSeq = true
					}
					sawSample = true
					lastSampleAt = time.Now()
					lastUS = sampleTimeUS(
						frame.Payload[(count-1)*schema.SampleSize:])
				case TypeEvent:
					event, decodeErr := DecodeEvent(frame.Payload)
					if decodeErr != nil {
						continue
					}
					// 事件也落盘，回放时才能复现超时/丢块现场。
					if err := recorder.Write(frame); err != nil {
						readErr = err
						break loop
					}
					if event.Reason == EventOverrun {
						meta.Overruns++
					}
					if event.Reason == EventSampleDrop {
						meta.SampleDropEvents++
						meta.DroppedSamples += event.Value
					}
					meta.Events = append(meta.Events, EventRecord{
						Reason: event.Reason.String(),
						Value:  event.Value,
						AtUS:   frame.TimeUS,
					})
					if event.Reason == EventRunStop {
						finished = true
						break loop
					}
				}
			}
		case err, ok := <-link.Errors():
			if ok && err != nil {
				readErr = err
			} else {
				readErr = errors.New("采集链路已关闭")
			}
			break loop
		case <-link.Done():
			readErr = errors.New("采集链路已关闭")
			break loop
		case <-progressC:
			elapsed := time.Since(startedAt)
			rate := 0.0
			if elapsed > 0 {
				rate = float64(samples) / elapsed.Seconds()
			}
			sinceSample := elapsed
			if sawSample {
				sinceSample = time.Since(lastSampleAt)
			}
			options.Progress(Progress{
				Elapsed:        elapsed,
				Total:          options.Duration,
				Samples:        samples,
				Blocks:         blocks,
				RateHz:         rate,
				MissingFrames:  meta.MissingFrames,
				DroppedSamples: meta.DroppedSamples,
				SinceSample:    sinceSample,
				TimedOut:       meta.TimedOut,
			})
		case <-timer.C:
			if !stopSent {
				// 固件没在时长内收尾：主动停止，再等一个宽限期收末块。
				stopSent = true
				meta.TimedOut = true
				if command, encodeErr := StopCommand(4).Encode(); encodeErr == nil {
					_ = link.SendRaw(command)
				}
				timer.Reset(options.Grace)
				continue
			}
			break loop
		}
	}

	closeErr := recorder.Close()
	meta.FinishedAt = time.Now().UTC()
	meta.Blocks = blocks
	meta.Samples = samples
	meta.Bytes = recorder.Bytes()
	// Completed 只表示固件确实回了 run_stop；超时可能仍有完整数据，分开记。
	meta.Completed = finished
	if sawSample {
		meta.ActualSeconds = float64(lastUS) / 1e6
	}
	if err := SaveMeta(options.Dir, meta); err != nil && readErr == nil {
		readErr = err
	}
	if closeErr != nil && readErr == nil {
		readErr = closeErr
	}
	return meta, readErr
}

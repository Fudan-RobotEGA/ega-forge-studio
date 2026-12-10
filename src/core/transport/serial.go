// Package transport 提供 Debug 串口链路：收发字节、切帧、统计诊断信息。
package transport

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"go.bug.st/serial"

	"egaforge/studio/src/core/protocol"
)

// Options 描述打开串口所需的参数。
type Options struct {
	Port     string
	Baudrate int
	// Raw 为 true 时不做帧解析，直接投递原始字节（对应 `ega debug monitor --raw`）。
	Raw bool
}

// PortInfo 是一条可用的串口设备。
type PortInfo struct {
	Path string `json:"path"`
}

// Stats 是链路的诊断信息。
type Stats struct {
	ReceivedBytes int64
	ParserErrors  int
	DroppedFrames int64
	LastSend      time.Duration
}

var (
	linuxDevicePattern = regexp.MustCompile(`^tty(?:ACM|USB|S)\d+$`)
	acmPattern         = regexp.MustCompile(`/ttyACM\d+$`)
	usbPattern         = regexp.MustCompile(`/ttyUSB\d+$`)
)

// ListPorts 枚举串口，按 /dev/ttyACM、/dev/ttyUSB、其它的顺序排序。
func ListPorts() ([]PortInfo, error) {
	paths, err := serial.GetPortsList()
	if err != nil {
		return nil, fmt.Errorf("无法枚举串口设备: %w", err)
	}
	seen := make(map[string]struct{}, len(paths))
	infos := make([]PortInfo, 0, len(paths))
	add := func(devicePath string) {
		if devicePath == "" {
			return
		}
		if _, exists := seen[devicePath]; exists {
			return
		}
		seen[devicePath] = struct{}{}
		infos = append(infos, PortInfo{Path: devicePath})
	}
	for _, devicePath := range paths {
		add(devicePath)
	}

	// 部分 Linux 环境不会把 USB CDC 设备暴露给枚举器，这里补扫设备节点。
	if entries, readErr := os.ReadDir("/dev"); readErr == nil {
		for _, entry := range entries {
			if linuxDevicePattern.MatchString(entry.Name()) {
				add(filepath.Join("/dev", entry.Name()))
			}
		}
	}

	sortPorts(infos)
	return infos, nil
}

func sortPorts(infos []PortInfo) {
	priority := func(devicePath string) int {
		switch {
		case acmPattern.MatchString(devicePath):
			return 0
		case usbPattern.MatchString(devicePath):
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(infos, func(left, right int) bool {
		leftPriority, rightPriority := priority(infos[left].Path), priority(infos[right].Path)
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}
		return infos[left].Path < infos[right].Path
	})
}

// Serial 是 Debug 串口链路。帧与错误通过通道投递，调用方以 Done() 判断链路结束。
type Serial struct {
	port    serial.Port
	options Options

	parser   protocol.StreamParser
	frames   chan protocol.Frame
	raw      chan []byte
	errs     chan error
	done     chan struct{}
	closeOne sync.Once

	mu            sync.Mutex
	sequences     [256]uint8
	receivedBytes int64
	parserErrors  int
	droppedFrames int64
	lastSend      time.Duration
	closed        bool
}

// Open 打开串口并启动读取协程。
func Open(options Options) (*Serial, error) {
	if options.Port == "" {
		return nil, errors.New("未指定串口")
	}
	if options.Baudrate <= 0 {
		return nil, fmt.Errorf("波特率必须是正整数: %d", options.Baudrate)
	}
	port, err := serial.Open(options.Port, &serial.Mode{BaudRate: options.Baudrate})
	if err != nil {
		return nil, fmt.Errorf("打开串口 %s 失败: %w", options.Port, err)
	}
	// 刚打开时收到的是打开之前积压的旧帧：适配器自己有一个约 2 KB 的
	// 先进先出缓冲（实测打开后立刻吐出 29 帧、每帧 69 字节），驱动里也
	// 可能残留上一次进程没读完的数据。这些帧的设备时间比当前时刻早几
	// 秒到几十秒，会让周期序号的第一次比较凭空跳一大段，所以连同开头
	// 一小段实时数据一起丢掉。
	if err := port.ResetInputBuffer(); err != nil {
		_ = port.Close()
		return nil, fmt.Errorf("清空串口 %s 输入缓冲失败: %w", options.Port, err)
	}
	if err := flushBacklog(port, startupFlushWindow); err != nil {
		_ = port.Close()
		return nil, fmt.Errorf("丢弃串口 %s 开头数据失败: %w", options.Port, err)
	}
	link := &Serial{
		port:    port,
		options: options,
		frames:  make(chan protocol.Frame, 256),
		raw:     make(chan []byte, 64),
		errs:    make(chan error, 1),
		done:    make(chan struct{}),
	}
	go link.readLoop()
	return link, nil
}

const (
	// startupFlushWindow 是打开串口后丢弃数据的时间窗口，足以盖住积压
	// 的旧帧和适配器吐出的第一批实时数据。
	startupFlushWindow = 60 * time.Millisecond
	// startupFlushSlice 是丢弃期间单次读取的超时，用来在窗口内反复尝试。
	startupFlushSlice = 4 * time.Millisecond
)

// flushBacklog 在指定窗口内读走并丢弃串口数据。
func flushBacklog(port serial.Port, window time.Duration) error {
	if err := port.SetReadTimeout(startupFlushSlice); err != nil {
		return err
	}
	defer func() { _ = port.SetReadTimeout(serial.NoTimeout) }()
	buffer := make([]byte, 4096)
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		if _, err := port.Read(buffer); err != nil {
			return err
		}
	}
	return nil
}

// Frames 返回解析后的帧通道；Raw 模式下始终为空。
func (link *Serial) Frames() <-chan protocol.Frame {
	return link.frames
}

// Raw 返回原始字节通道；非 Raw 模式下始终为空。
func (link *Serial) Raw() <-chan []byte {
	return link.raw
}

// Errors 返回链路错误；首个错误之后链路即结束。
func (link *Serial) Errors() <-chan error {
	return link.errs
}

// Done 在链路关闭或出错后关闭。
func (link *Serial) Done() <-chan struct{} {
	return link.done
}

// Stats 返回诊断信息快照。
func (link *Serial) Stats() Stats {
	link.mu.Lock()
	defer link.mu.Unlock()
	return Stats{
		ReceivedBytes: link.receivedBytes,
		ParserErrors:  link.parserErrors,
		DroppedFrames: link.droppedFrames,
		LastSend:      link.lastSend,
	}
}

// Send 按消息 ID 分配序号并发送一帧。
func (link *Serial) Send(frame protocol.Frame) error {
	link.mu.Lock()
	sequence := link.sequences[frame.MessageID]
	link.sequences[frame.MessageID] = (sequence + 1) & 0xff
	closed := link.closed
	link.mu.Unlock()
	if closed {
		return errors.New("串口尚未连接")
	}
	frame.Sequence = sequence
	encoded, err := protocol.Encode(frame)
	if err != nil {
		return err
	}
	started := time.Now()
	if _, err := link.port.Write(encoded); err != nil {
		return fmt.Errorf("串口写入失败: %w", err)
	}
	if err := link.port.Drain(); err != nil {
		return fmt.Errorf("串口排空失败: %w", err)
	}
	link.mu.Lock()
	link.lastSend = time.Since(started)
	link.mu.Unlock()
	return nil
}

// SendRaw 直接写入字节，不做封装；供 `debug send --raw` 之类的场景使用。
func (link *Serial) SendRaw(data []byte) error {
	link.mu.Lock()
	closed := link.closed
	link.mu.Unlock()
	if closed {
		return errors.New("串口尚未连接")
	}
	if _, err := link.port.Write(data); err != nil {
		return fmt.Errorf("串口写入失败: %w", err)
	}
	return link.port.Drain()
}

// Close 关闭串口；可重复调用。
func (link *Serial) Close() error {
	var closeErr error
	link.closeOne.Do(func() {
		link.mu.Lock()
		link.closed = true
		link.mu.Unlock()
		close(link.done)
		closeErr = link.port.Close()
	})
	return closeErr
}

func (link *Serial) readLoop() {
	buffer := make([]byte, 4096)
	for {
		count, err := link.port.Read(buffer)
		if count > 0 {
			link.handleBytes(buffer[:count])
		}
		if err != nil {
			if link.isClosed() {
				return
			}
			link.fail(fmt.Errorf("串口读取失败: %w", err))
			return
		}
	}
}

func (link *Serial) handleBytes(data []byte) {
	chunk := make([]byte, len(data))
	copy(chunk, data)

	if link.options.Raw {
		link.mu.Lock()
		link.receivedBytes += int64(len(chunk))
		link.mu.Unlock()
		select {
		case link.raw <- chunk:
		default:
			link.countDrop()
		}
		return
	}

	frames := link.parser.Feed(chunk)
	link.mu.Lock()
	link.receivedBytes += int64(len(chunk))
	link.parserErrors = link.parser.ErrorCount
	link.mu.Unlock()
	for _, frame := range frames {
		select {
		case link.frames <- frame:
		default:
			link.countDrop()
		}
	}
}

func (link *Serial) countDrop() {
	link.mu.Lock()
	link.droppedFrames++
	link.mu.Unlock()
}

func (link *Serial) isClosed() bool {
	link.mu.Lock()
	defer link.mu.Unlock()
	return link.closed
}

func (link *Serial) fail(err error) {
	select {
	case link.errs <- err:
	default:
	}
	_ = link.Close()
}

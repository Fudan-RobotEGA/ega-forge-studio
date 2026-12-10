// Package session 维护一个 Debug 串口会话：连接、收发、事件分发与变量读写。
//
// 对应旧 TypeScript 版（已随 _tools/host 删除）的 debug_session.ts，供 GUI 使用；
// CLI 各命令直接使用 transport，不需要本包。
package session

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/protocol"
	"egaforge/studio/internal/transport"
)

// Status 是会话的当前状态快照。
type Status struct {
	Connected     bool   `json:"connected"`
	Port          string `json:"port"`
	Baudrate      int    `json:"baudrate"`
	ReceivedBytes int64  `json:"receivedBytes"`
	ParserErrors  int    `json:"parserErrors"`
	LastSendMs    int64  `json:"lastSendMs"`
	DroppedFrames int64  `json:"droppedFrames"`
}

// TelemetryValue 是解码后的一个遥测字段。
type TelemetryValue struct {
	Name  string  `json:"name"`
	Units string  `json:"units"`
	Value float64 `json:"value"`
}

// Decoded 是一条帧的解码结果。
type Decoded struct {
	Kind       string           `json:"kind"`
	Level      string           `json:"level,omitempty"`
	Text       string           `json:"text,omitempty"`
	Fields     []TelemetryValue `json:"fields,omitempty"`
	VariableID uint8            `json:"variableId,omitempty"`
	Status     uint8            `json:"status,omitempty"`
	Value      any              `json:"value,omitempty"`
	HasValue   bool             `json:"hasValue,omitempty"`
}

// Event 是会话推送的事件。
type Event struct {
	Kind string `json:"kind"`
	// Frame 是单帧事件（kind=frame）的载荷。
	Frame *Frame `json:"frame,omitempty"`
	// Frames 是批量事件（kind=frames）的载荷：界面每 50 ms 收一批，
	// 而不是每秒被 1 kHz 数据打断上千次。
	Frames  []Frame `json:"frames,omitempty"`
	Message string  `json:"message,omitempty"`
	Status  Status  `json:"status"`
}

// Frame 是推送给界面的帧视图。
type Frame struct {
	HostTimeMs int64   `json:"hostTimeMs"`
	MessageID  uint8   `json:"messageId"`
	Sequence   uint8   `json:"sequence"`
	TimeUS     uint64  `json:"timeUs"`
	PayloadHex string  `json:"payloadHex"`
	Decoded    Decoded `json:"decoded"`
}

// VarRead 是一次变量读取的结果。
type VarRead struct {
	VariableID uint8  `json:"variableId"`
	Status     uint8  `json:"status"`
	Type       uint8  `json:"type"`
	Value      any    `json:"value"`
	TimeUS     uint64 `json:"timeUs"`
}

type waiter struct {
	variableID uint8
	frames     chan protocol.Frame
}

// Session 持有单个串口会话。
type Session struct {
	mu        sync.Mutex
	cfg       *config.Config
	link      *transport.Serial
	port      string
	baudrate  int
	listeners map[int]func(Event)
	nextID    int
	waiter    *waiter
	dispatch  chan struct{}
}

// New 创建会话。
func New(cfg *config.Config) *Session {
	return &Session{cfg: cfg, listeners: map[int]func(Event){}}
}

// SetConfig 在配置文件重新加载后更新会话使用的配置。
func (s *Session) SetConfig(cfg *config.Config) {
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
}

// Subscribe 注册事件监听，返回取消函数。
func (s *Session) Subscribe(listener func(Event)) func() {
	s.mu.Lock()
	id := s.nextID
	s.nextID++
	s.listeners[id] = listener
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}

// Connected 报告是否已连接。
func (s *Session) Connected() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.link != nil
}

// Status 返回当前状态快照。
func (s *Session) Status() Status {
	s.mu.Lock()
	link := s.link
	status := Status{Port: s.port, Baudrate: s.baudrate, Connected: link != nil}
	s.mu.Unlock()
	if link != nil {
		stats := link.Stats()
		status.ReceivedBytes = stats.ReceivedBytes
		status.ParserErrors = stats.ParserErrors
		status.DroppedFrames = stats.DroppedFrames
		status.LastSendMs = stats.LastSend.Milliseconds()
	}
	return status
}

// Connect 打开串口并开始分发事件。
func (s *Session) Connect(options transport.Options) error {
	if err := s.Disconnect(); err != nil {
		return err
	}
	link, err := transport.Open(options)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.link = link
	s.port = options.Port
	s.baudrate = options.Baudrate
	done := make(chan struct{})
	s.dispatch = done
	s.mu.Unlock()

	go s.dispatchLoop(link, done)
	s.emit(Event{Kind: "status", Status: s.Status()})
	return nil
}

// Disconnect 关闭串口。
func (s *Session) Disconnect() error {
	s.mu.Lock()
	link := s.link
	done := s.dispatch
	s.link = nil
	s.port = ""
	s.baudrate = 0
	s.dispatch = nil
	currentWaiter := s.waiter
	s.waiter = nil
	s.mu.Unlock()

	if currentWaiter != nil {
		close(currentWaiter.frames)
	}
	if link == nil {
		return nil
	}
	_ = link.Close()
	if done != nil {
		<-done
	}
	s.emit(Event{Kind: "status", Status: s.Status()})
	return nil
}

// Send 按消息 ID 分配序号发送一帧。
func (s *Session) Send(frame protocol.Frame) error {
	s.mu.Lock()
	link := s.link
	s.mu.Unlock()
	if link == nil {
		return errors.New("Debug 串口尚未连接")
	}
	return link.Send(frame)
}

// ReadVariable 读取一个变量，等待对应回复。
func (s *Session) ReadVariable(variableID uint8, timeout time.Duration) (VarRead, error) {
	s.mu.Lock()
	cfg := s.cfg
	link := s.link
	s.mu.Unlock()
	if link == nil {
		return VarRead{}, errors.New("Debug 串口尚未连接")
	}
	requestID, err := cfg.DebugMessageID("vartable_request")
	if err != nil {
		return VarRead{}, err
	}
	replyID, err := cfg.DebugMessageID("vartable_reply")
	if err != nil {
		return VarRead{}, err
	}

	wait := &waiter{variableID: variableID, frames: make(chan protocol.Frame, 1)}
	s.mu.Lock()
	if s.waiter != nil {
		s.mu.Unlock()
		return VarRead{}, errors.New("已有变量请求在等待回复")
	}
	s.waiter = wait
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.waiter == wait {
			s.waiter = nil
		}
		s.mu.Unlock()
	}()

	if err := link.Send(protocol.BuildVarRead(variableID, requestID)); err != nil {
		return VarRead{}, err
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case frame, open := <-wait.frames:
		if !open {
			return VarRead{}, errors.New("串口已断开")
		}
		reply, err := protocol.DecodeVarReply(frame, replyID)
		if err != nil {
			return VarRead{}, err
		}
		return VarRead{
			VariableID: reply.VariableID,
			Status:     reply.Status,
			Type:       uint8(reply.Type),
			Value:      normalizeValue(reply.Value),
			TimeUS:     reply.TimeUS,
		}, nil
	case <-timer.C:
		return VarRead{}, errors.New("等待设备变量回复超时")
	case <-link.Done():
		return VarRead{}, errors.New("串口已断开")
	}
}

// WriteVariable 校验并发送变量写请求。
func (s *Session) WriteVariable(variableID uint8, value any) error {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	requestID, err := cfg.DebugMessageID("vartable_request")
	if err != nil {
		return err
	}
	entry, configured := cfg.VariableByID(int64(variableID))
	if !configured {
		return fmt.Errorf("变量 %d 未在配置中定义", variableID)
	}
	if entry.Access == "read_only" {
		return errors.New("变量 " + entry.Name + " 是只读的")
	}
	variableType, err := protocol.ParseVarType(entry.Type)
	if err != nil {
		return err
	}
	frame, err := protocol.BuildVarWrite(variableID, variableType, value, requestID)
	if err != nil {
		return err
	}
	return s.Send(frame)
}

func (s *Session) dispatchLoop(link *transport.Serial, done chan struct{}) {
	defer close(done)
	defer func() {
		s.mu.Lock()
		if s.link == link {
			s.link = nil
			s.port = ""
			s.baudrate = 0
			s.dispatch = nil
		}
		s.mu.Unlock()
		s.emit(Event{Kind: "status", Status: s.Status()})
	}()
	for {
		select {
		case frame := <-link.Frames():
			s.handleFrame(frame)
		case err := <-link.Errors():
			s.mu.Lock()
			wait := s.waiter
			s.waiter = nil
			s.mu.Unlock()
			if wait != nil {
				close(wait.frames)
			}
			s.emit(Event{Kind: "error", Message: err.Error(), Status: s.Status()})
			return
		case <-link.Done():
			return
		}
	}
}

func (s *Session) handleFrame(frame protocol.Frame) {
	s.mu.Lock()
	cfg := s.cfg
	wait := s.waiter
	replyID, _ := cfg.DebugMessageID("vartable_reply")
	s.mu.Unlock()

	if wait != nil && frame.MessageID == replyID && len(frame.Payload) >= 3 && frame.Payload[2] == wait.variableID {
		s.mu.Lock()
		s.waiter = nil
		s.mu.Unlock()
		wait.frames <- frame
	}

	event := Event{
		Kind: "frame",
		Frame: &Frame{
			HostTimeMs: time.Now().UnixMilli(),
			MessageID:  frame.MessageID,
			Sequence:   frame.Sequence,
			TimeUS:     frame.TimeUS,
			PayloadHex: hexString(frame.Payload),
			Decoded:    decodeFrame(cfg, frame),
		},
		Status: s.Status(),
	}
	s.emit(event)
}

func (s *Session) emit(event Event) {
	s.mu.Lock()
	listeners := make([]func(Event), 0, len(s.listeners))
	for _, listener := range s.listeners {
		listeners = append(listeners, listener)
	}
	s.mu.Unlock()
	for _, listener := range listeners {
		listener(event)
	}
}

func decodeFrame(cfg *config.Config, frame protocol.Frame) Decoded {
	debug := cfg.Debug()
	for _, name := range config.LogLevelNames {
		if id, err := cfg.DebugMessageID(name); err == nil && id == frame.MessageID {
			level := name
			if len(level) > 4 {
				level = level[4:]
			}
			return Decoded{Kind: "log", Level: upper(level), Text: trimNul(string(frame.Payload))}
		}
	}
	if id, err := cfg.DebugMessageID("telemetry"); err == nil && id == frame.MessageID {
		if fields := decodeTelemetry(cfg, frame.Payload); fields != nil {
			return Decoded{Kind: "telemetry", Fields: fields}
		}
	}
	if id, err := cfg.DebugMessageID("vartable_reply"); err == nil && id == frame.MessageID {
		if reply, err := protocol.DecodeVarReply(frame, id); err == nil {
			return Decoded{
				Kind:       "var_reply",
				VariableID: reply.VariableID,
				Status:     reply.Status,
				Value:      normalizeValue(reply.Value),
				HasValue:   reply.HasType,
			}
		}
	}
	_ = debug
	return Decoded{Kind: "raw"}
}

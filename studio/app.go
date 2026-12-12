package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"egaforge/studio/internal/config"
	"egaforge/studio/internal/protocol"
	"egaforge/studio/internal/session"
	"egaforge/studio/internal/transport"
)

// varReadTimeout 是 GUI 读取变量的等待上限。
const varReadTimeout = 5 * time.Second

// App 是绑定给前端的应用对象。
type App struct {
	ctx        context.Context
	closeGuard atomic.Bool
	// opMu 保护工程、编辑写入和调试源的切换。会话回调与演示循环不能持有该锁。
	opMu       sync.Mutex
	root       string
	failedRoot string     // 最近一次打开失败的目录，仅用于只读诊断
	versionMu  sync.Mutex // 版本查询可跨工程复用缓存，独立于 opMu
	manifest   *config.Manifest
	editTarget string
	editConfig *config.Config
	editEpoch  uint64
	loadError  string
	launchRoot string
	launchDemo bool
	config     *config.Config
	session    *session.Session
	demo       atomic.Bool
	demoStop   chan struct{}
	demoDone   chan struct{}

	// frameMu 保护 frames 缓冲；批量推送的节奏见 frameBatchInterval。
	flushMu   sync.Mutex
	frameMu   sync.Mutex
	frames    []session.Frame
	batchStop chan struct{}

	// framesSent 累计推送给前端的帧数；界面用它和前端采样率对比，
	// 区分「后端没发」和「前端没收」，是排查丢帧的唯一客观依据。
	framesSent atomic.Uint64
	// sink 供测试替换事件出口；为 nil 时推送到 Wails 前端。
	sink func(session.Event)

	// window 是最近一次「未最大化」的窗口几何，退出时写盘；
	// windowStop 用来停掉采样协程。
	windowMu   sync.Mutex
	window     windowGeometry
	windowStop chan struct{}
}

// NewApp 创建应用对象；demo 为 true 时启动即进入演示模式。
func NewApp(demo bool) *App {
	app := &App{session: session.New(nil), launchDemo: demo}
	app.session.Subscribe(app.emit)
	return app
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	applyWindowGeometry(ctx)
	a.trackWindowGeometry(ctx)
	a.startFrameBatcher()
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if a.loadError != "" {
		return
	}
	root, err := locateProject(a.launchRoot)
	if err == nil {
		_, err = a.loadProjectLocked(root, false)
	}
	if err != nil {
		a.root = root
		a.loadError = err.Error()
		runtime.LogError(ctx, a.loadError)
		return
	}
	if a.launchDemo && a.config != nil {
		a.startDemo()
	}
}

func (a *App) shutdown(ctx context.Context) {
	a.persistWindowGeometry(ctx)
	a.opMu.Lock()
	defer a.opMu.Unlock()
	a.stopDemo()
	_ = a.session.Disconnect()
	a.stopFrameBatcher()
}

const (
	// frameBatchInterval 是批量推送的节奏。1 kHz 逐帧调用 EventsEmit 会让前端
	// 每秒被上千次事件打断，界面连点都点不动；50 ms 一批既省开销又看不出延迟。
	frameBatchInterval = 50 * time.Millisecond
	// frameBatchSize 是单批上限：突发时提前发送，避免延迟随缓冲增长。
	frameBatchSize = 200
)

// emit 把会话事件推给前端。帧事件进缓冲按批发送，其余事件立即发送。
func (a *App) emit(event session.Event) {
	if event.Kind == "frame" {
		a.framesSent.Add(1)
	}
	if a.sink != nil {
		a.sink(event)
		return
	}
	if a.ctx == nil {
		return
	}
	if event.Kind != "frame" || event.Frame == nil {
		// 非帧事件前先冲掉缓冲：清空、报错必须排在它前面收到的帧之后。
		a.flushFrames()
		runtime.EventsEmit(a.ctx, "session", event)
		return
	}
	a.frameMu.Lock()
	a.frames = append(a.frames, *event.Frame)
	full := len(a.frames) >= frameBatchSize
	a.frameMu.Unlock()
	if full {
		a.flushFrames()
	}
}

// flushFrames 把缓冲的帧合成一次事件推给前端；缓冲为空时什么也不做。
func (a *App) flushFrames() {
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	a.frameMu.Lock()
	buffered := a.frames
	a.frames = nil
	a.frameMu.Unlock()
	if len(buffered) == 0 || a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, "session", session.Event{
		Kind:   "frames",
		Frames: buffered,
		Status: a.status(),
	})
}

// 切换调试源时丢弃尚未推送的批次。等正在推送的批次结束，再通知前端清空。
func (a *App) clearFrames() {
	a.flushMu.Lock()
	a.frameMu.Lock()
	a.frames = nil
	a.framesSent.Store(0)
	a.frameMu.Unlock()
	a.flushMu.Unlock()
	a.emit(session.Event{Kind: "clear", Status: a.status()})
}

// startFrameBatcher 按 frameBatchInterval 定时冲刷缓冲。
func (a *App) startFrameBatcher() {
	a.frameMu.Lock()
	if a.batchStop != nil {
		a.frameMu.Unlock()
		return
	}
	stop := make(chan struct{})
	a.batchStop = stop
	a.frameMu.Unlock()
	go func() {
		ticker := time.NewTicker(frameBatchInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				a.flushFrames()
			}
		}
	}()
}

// stopFrameBatcher 停止定时冲刷，并把残留的帧发完。
func (a *App) stopFrameBatcher() {
	a.frameMu.Lock()
	stop := a.batchStop
	a.batchStop = nil
	a.frameMu.Unlock()
	if stop != nil {
		close(stop)
	}
	a.flushFrames()
}

// EmittedFrames 返回累计推送给前端的帧数，供界面计算发送速率。
func (a *App) EmittedFrames() uint64 {
	return a.framesSent.Load()
}

// status 在演示模式下返回合成状态，其余情况透传真实会话。
func (a *App) status() session.Status {
	if a.demo.Load() {
		return session.Status{Connected: true, Port: "demo", Baudrate: 115200}
	}
	return a.session.Status()
}

// ---- 演示模式 ----

func (a *App) startDemo() {
	a.demo.Store(true)
	if a.demoStop != nil {
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	a.demoStop = stop
	a.demoDone = done
	go a.demoLoop(a.config, stop, done)
}

// stopDemo 关闭演示循环并等它真正退出。循环可能在 stop 关闭的同一毫秒里
// 已经进入推送，如果紧接着就发 clear，那一帧会排在 clear 之后，
// 曲线被重新画出来，看起来像「关了演示数据还在」。
func (a *App) stopDemo() {
	a.demo.Store(false)
	if a.demoStop == nil {
		return
	}
	close(a.demoStop)
	a.demoStop = nil
	<-a.demoDone
	a.demoDone = nil
}

func (a *App) demoLoop(cfg *config.Config, stop, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	started := time.Now()
	telemetryID := uint8(0x70)
	logID := uint8(0x21)
	rawID := uint8(0)
	rawConfigured := false
	if cfg != nil {
		if id, err := cfg.DebugMessageID("telemetry"); err == nil {
			telemetryID = id
		}
		if id, err := cfg.DebugMessageID("log_info"); err == nil {
			logID = id
		}
		// raw_debug 是配置里给自定义载荷预留的消息；没配就不演示原始字节通道。
		if id, err := cfg.DebugMessageID("raw_debug"); err == nil {
			rawID, rawConfigured = id, true
		}
	}
	tick := 0
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		// 双保险：即使 stop 通道漏关，只要演示标志已清就退出循环。
		if !a.demo.Load() {
			return
		}
		if cfg == nil {
			continue
		}
		fields := cfg.TelemetryFields()
		if len(fields) == 0 {
			continue
		}
		elapsed := time.Since(started).Seconds()
		now := time.Now().UnixMilli()
		a.emit(session.Event{
			Kind: "frame",
			Frame: &session.Frame{
				HostTimeMs: now,
				MessageID:  telemetryID,
				TimeUS:     uint64(elapsed * 1_000_000),
				Decoded:    session.Decoded{Kind: "telemetry", Fields: demoValues(elapsed, fields)},
			},
			Status: a.status(),
		})

		// 每 5 帧（10 Hz）补一条 FireWater 数值日志，用来验证日志→曲线的解析通道。
		if tick%5 == 0 {
			// ch0 是 1 Hz 方波，专门用来对比「阶梯 / 直线」两种连线方式的差别。
			square := 0.0
			if int(elapsed*2)%2 == 0 {
				square = 1.0
			}
			text := fmt.Sprintf("attitude: %.3f, %.3f, %.3f",
				square,
				math.Cos(elapsed*2*math.Pi*0.25),
				math.Sin(elapsed*2*math.Pi*0.6))
			a.emit(session.Event{
				Kind: "frame",
				Frame: &session.Frame{
					HostTimeMs: now,
					MessageID:  logID,
					TimeUS:     uint64(elapsed * 1_000_000),
					Decoded:    session.Decoded{Kind: "log", Level: "INFO", Text: text},
				},
				Status: a.status(),
			})

			// 同时补一帧原始字节消息，用来验证「原始字节通道」：载荷没有遥测 schema，
			// 界面只能按字节拆成 raw_debug.b0/b1/b2 三条通道。
			if rawConfigured {
				payload := demoRawPayload(elapsed, tick)
				a.emit(session.Event{
					Kind: "frame",
					Frame: &session.Frame{
						HostTimeMs: now,
						MessageID:  rawID,
						Sequence:   uint8(tick % 256),
						TimeUS:     uint64(elapsed * 1_000_000),
						PayloadHex: hex.EncodeToString(payload),
						Decoded:    session.Decoded{Kind: "raw"},
					},
					Status: a.status(),
				})
			}
		}
		tick++
	}
}

// demoRawPayload 合成 3 字节载荷：循环计数、1 Hz 方波、正弦（都落在 0..255）。
func demoRawPayload(elapsed float64, tick int) []byte {
	square := 0.0
	if int(elapsed*2)%2 == 0 {
		square = 255
	}
	sine := (math.Sin(elapsed*2*math.Pi*0.6) + 1) * 127.5
	return []byte{byte(tick % 256), byte(square), byte(sine)}
}

// SetDemo 打开或关闭演示模式；切换数据源时先断开真实串口，再清空旧数据。
func (a *App) SetDemo(enabled bool) error {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if enabled {
		if _, err := a.requireSession(); err != nil {
			return err
		}
		_ = a.session.Disconnect()
		a.startDemo()
		a.clearFrames()
		return nil
	}
	a.stopDemo()
	a.clearFrames()
	return nil
}

// Demo 报告当前是否处于演示模式。
func (a *App) Demo() bool {
	return a.demo.Load()
}

func (a *App) requireConfig() (*config.Config, error) {
	cfg := a.config
	if cfg == nil {
		return nil, errors.New("项目配置未加载")
	}
	return cfg, nil
}

func (a *App) requireSession() (*session.Session, error) {
	if a.config == nil {
		return nil, errors.New("请先选择竞赛调试目标")
	}
	return a.session, nil
}

// Ports 返回可用串口。
func (a *App) Ports() ([]transport.PortInfo, error) {
	return transport.ListPorts()
}

// Status 返回当前会话状态。
func (a *App) Status() (session.Status, error) {
	return a.status(), nil
}

// Connect 打开 Debug 串口。
func (a *App) Connect(port string, baudrate int) error {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	debugSession, err := a.requireSession()
	if err != nil {
		return err
	}
	if strings.TrimSpace(port) == "" {
		return errors.New("请选择串口")
	}
	// 旧串口或演示循环完全退出后再启用下一条数据源。
	a.stopDemo()
	if err := debugSession.Disconnect(); err != nil {
		return err
	}
	a.clearFrames()
	if baudrate <= 0 {
		baudrate = 115200
	}
	return debugSession.Connect(transport.Options{Port: port, Baudrate: baudrate})
}

// Disconnect 关闭 Debug 串口；演示模式下等价于关闭演示。
func (a *App) Disconnect() error {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	debugSession, err := a.requireSession()
	if err != nil {
		return err
	}
	a.stopDemo()
	err = debugSession.Disconnect()
	a.clearFrames()
	return err
}

// Variables 返回配置声明的变量表。
func (a *App) Variables() ([]config.VariableEntry, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	cfg, err := a.requireConfig()
	if err != nil {
		return nil, err
	}
	return cfg.VariableEntries(), nil
}

// TelemetryFields 返回遥测字段名，供图表通道选择。
func (a *App) TelemetryFields() ([]string, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	cfg, err := a.requireConfig()
	if err != nil {
		return nil, err
	}
	fields := cfg.TelemetryFields()
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		names = append(names, field.Name)
	}
	return names, nil
}

// ReadVariable 读取一个 VarTable 变量。
func (a *App) ReadVariable(id int) (session.VarRead, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if id < 1 || id > 0xff {
		return session.VarRead{}, errors.New("变量 ID 必须是 0x01 到 0xff 的整数")
	}
	debugSession, err := a.requireSession()
	if err != nil {
		return session.VarRead{}, err
	}
	return debugSession.ReadVariable(uint8(id), varReadTimeout)
}

// WriteVariable 写入一个 VarTable 变量，值按配置声明的类型解析。
func (a *App) WriteVariable(id int, rawValue string) error {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if id < 1 || id > 0xff {
		return errors.New("变量 ID 必须是 0x01 到 0xff 的整数")
	}
	cfg, err := a.requireConfig()
	if err != nil {
		return err
	}
	debugSession, err := a.requireSession()
	if err != nil {
		return err
	}
	entry, configured := cfg.VariableByID(int64(id))
	if !configured {
		return fmt.Errorf("变量 %d 未在配置中定义", id)
	}
	variableType, err := protocol.ParseVarType(entry.Type)
	if err != nil {
		return err
	}
	value, err := parseValue(variableType, rawValue)
	if err != nil {
		return fmt.Errorf("变量值无法解析为 %s: %s", entry.Type, rawValue)
	}
	return debugSession.WriteVariable(uint8(id), value)
}

// Send 发送一条原始 Debug 消息。
func (a *App) Send(id int, encoding string, payload string) error {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	if id < 0 || id > 0xff {
		return errors.New("消息 ID 必须是 0x00 到 0xff")
	}
	debugSession, err := a.requireSession()
	if err != nil {
		return err
	}
	var data []byte
	switch encoding {
	case "text":
		data = []byte(payload)
	case "hex":
		normalized := strings.ReplaceAll(strings.ReplaceAll(payload, " ", ""), "-", "")
		if len(normalized)%2 != 0 {
			return errors.New("HEX payload 必须是偶数个十六进制字符")
		}
		for index := 0; index < len(normalized); index += 2 {
			byteValue, err := strconv.ParseUint(normalized[index:index+2], 16, 8)
			if err != nil {
				return errors.New("HEX payload 包含非法字符")
			}
			data = append(data, byte(byteValue))
		}
	default:
		return errors.New("编码必须是 text 或 hex")
	}
	return debugSession.Send(protocol.BuildRaw(uint8(id), data))
}

func parseValue(variableType protocol.VarType, raw string) (any, error) {
	trimmed := strings.TrimSpace(raw)
	switch variableType {
	case protocol.TypeBool:
		return strconv.ParseBool(trimmed)
	case protocol.TypeFloat32:
		value, err := strconv.ParseFloat(trimmed, 32)
		return float32(value), err
	case protocol.TypeInt8, protocol.TypeInt16, protocol.TypeInt32:
		return strconv.ParseInt(trimmed, 10, 32)
	case protocol.TypeUint8, protocol.TypeUint16, protocol.TypeUint32:
		return strconv.ParseUint(trimmed, 10, 32)
	default:
		return nil, errors.New("不支持的变量类型")
	}
}

// MessageView 是一条 Debug 消息配置。
type MessageView struct {
	Name string `json:"name"`
	ID   int    `json:"id"`
}

// DebugInfo 是「连接」页展示的 Debug 配置摘要。
type DebugInfo struct {
	ProjectRoot     string          `json:"projectRoot"`
	Target          string          `json:"target"`
	DebugPort       string          `json:"debugPort"`
	Flags           map[string]bool `json:"flags"`
	Messages        []MessageView   `json:"messages"`
	TelemetryFields []string        `json:"telemetryFields"`
	VariableCount   int             `json:"variableCount"`
}

// DebugInfo 返回 Debug 配置摘要。
func (a *App) DebugInfo() (DebugInfo, error) {
	a.opMu.Lock()
	defer a.opMu.Unlock()
	cfg, err := a.requireConfig()
	if err != nil {
		return DebugInfo{}, err
	}
	messages := make([]MessageView, 0, 16)
	for _, entry := range cfg.DebugMessages() {
		messages = append(messages, MessageView{Name: entry.Name, ID: int(entry.ID)})
	}
	fields := make([]string, 0, 16)
	for _, field := range cfg.TelemetryFields() {
		fields = append(fields, field.Name)
	}
	return DebugInfo{
		ProjectRoot:     a.root,
		Target:          cfg.Target,
		DebugPort:       cfg.DebugPort(),
		Flags:           cfg.DebugEnabledFlags(),
		Messages:        messages,
		TelemetryFields: fields,
		VariableCount:   len(cfg.VariableEntries()),
	}, nil
}

// demoValues 生成演示模式的一帧合成遥测：不同相位的正弦叠加，便于区分通道。
func demoValues(elapsed float64, fields []config.TelemetryField) []session.TelemetryValue {
	values := make([]session.TelemetryValue, 0, len(fields))
	for index, field := range fields {
		amplitude := 1 + float64(index)*0.5
		frequency := 0.3 + float64(index)*0.12
		values = append(values, session.TelemetryValue{
			Name:  field.Name,
			Units: field.Units,
			Value: math.Round(math.Sin(elapsed*2*math.Pi*frequency+float64(index))*amplitude*1000) / 1000,
		})
	}
	return values
}

// EnableCloseGuard 在前端注册监听后启用，窗口关闭和菜单退出走同一份草稿确认。
func (a *App) EnableCloseGuard() { a.closeGuard.Store(true) }

func (a *App) beforeClose(ctx context.Context) bool {
	if !a.closeGuard.Load() {
		return false
	}
	if a.ctx != nil {
		runtime.EventsEmit(ctx, "close-requested")
	}
	return true
}

// Quit 由前端确认后调用，放行本次原生关闭请求。
func (a *App) Quit() {
	a.closeGuard.Store(false)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
	}
}

// SaveText 弹出保存对话框并写入文本内容，返回实际保存路径。
func (a *App) SaveText(defaultName string, contents string) (string, error) {
	if a.ctx == nil {
		return "", errors.New("应用尚未初始化")
	}
	path, err := runtime.SaveFileDialog(a.ctx, runtime.SaveDialogOptions{
		Title:           "导出数据",
		DefaultFilename: defaultName,
	})
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

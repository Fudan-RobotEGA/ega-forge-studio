package commands

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/protocol"
	"egaforge/studio/internal/session"
	"egaforge/studio/internal/transport"
)

func newDebugRecordCommand(settings *utils.Options) *cobra.Command {
	var flags *utils.ConnectionFlags
	var messageID int
	var output string
	var duration float64
	var tickField string
	var stallWarning time.Duration
	command := &cobra.Command{
		Use:   "record",
		Short: "把配置声明的 telemetry 帧记录为 CSV；默认持续运行，Ctrl+C 退出",
		Long: "按 robot.yaml 的 debug.telemetry_fields 解码每一帧为 CSV 一行。\n" +
			"首列 time_us 是设备上电后的微秒计时（不是主机时间，重启后归零），\n" +
			"其后按声明顺序排列字段；日志帧回显到 stderr 而不写入 CSV。",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runRecord(cmd, settings, flags, messageID, output, duration,
				tickField, stallWarning)
		},
	}
	flags = utils.AddConnectionFlags(command)
	command.Flags().IntVar(&messageID, "id", -1, "遥测帧消息 ID；默认取配置里的 telemetry 消息")
	command.Flags().StringVar(&output, "csv", "", "CSV 输出路径")
	command.Flags().Float64Var(&duration, "duration", 0, "记录秒数；0 表示持续记录")
	command.Flags().StringVar(&tickField, "tick-field", "tick",
		"用于缺帧统计的无符号字段名；留空时不统计")
	command.Flags().DurationVar(&stallWarning, "stall-warning", stallWarningDefault,
		"超过该时长未收到帧时在 stderr 告警；0 关闭静默检测")
	return command
}

func runRecord(command *cobra.Command, settings *utils.Options,
	flags *utils.ConnectionFlags, messageID int, output string, duration float64,
	tickField string, stallWarning time.Duration) error {
	if output == "" {
		return errors.New("请用 --csv 指定输出文件")
	}
	cfg, err := resolveConfig(settings, settings.Target)
	if err != nil {
		return err
	}
	fields := cfg.TelemetryFields()
	if len(fields) == 0 {
		return errors.New("配置没有声明 debug.telemetry_fields，无法按字段解码")
	}
	payloadSize := session.TelemetryPayloadSize(fields)
	if payloadSize == 0 {
		return errors.New("telemetry 字段含未知类型，请先检查目标配置")
	}

	wanted := uint8(0)
	levels := logLevels(cfg)
	if messageID >= 0 {
		if messageID > 0xff {
			return errors.New("--id 必须是 0 到 0xff 的整数")
		}
		wanted = uint8(messageID)
	} else {
		ids, idErr := cfg.DebugMessageID("telemetry")
		if idErr != nil {
			return errors.New("配置中没有 telemetry 消息 ID；请用 --id 指定")
		}
		wanted = ids
	}

	tickIndex := -1
	tickMask := uint64(0)
	if tickField != "" {
		for index, field := range fields {
			if field.Name != tickField {
				continue
			}
			size, signed := telemetryKind(field.TypeName)
			if size == 0 || signed {
				return fmt.Errorf("--tick-field %s 必须是无符号整数字段", tickField)
			}
			tickIndex = index
			tickMask = 1<<(8*uint(size)) - 1
			break
		}
		if tickIndex < 0 {
			return fmt.Errorf("配置里没有名为 %s 的字段；请用 --tick-field 指定", tickField)
		}
	}

	link, err := utils.OpenDebugSerial(command, cfg, flags)
	if err != nil {
		return err
	}
	defer func() { _ = link.Close() }()

	fmt.Fprintf(os.Stderr, "记录遥测: 消息 0x%02x, 载荷 %d 字节, 字段 %s\n",
		wanted, payloadSize, describeFields(fields))

	file, err := os.Create(output)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	notes := openSidecar(output + ".log")
	defer notes.close()

	writer := csv.NewWriter(file)
	header := make([]string, 0, len(fields)+2)
	header = append(header, "time_us", "host_us")
	for _, field := range fields {
		header = append(header, field.Name)
	}
	if err := writer.Write(header); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var deadline <-chan time.Time
	if duration > 0 {
		timer := time.NewTimer(time.Duration(duration * float64(time.Second)))
		defer timer.Stop()
		deadline = timer.C
	}

	frames := 0
	missing := 0
	repeated := 0
	invalid := 0
	var firstTick, previousTick uint64
	started := time.Now()

	var reboots rebootStats

	var stalls *silenceTracker
	var stallC <-chan time.Time
	if stallWarning > 0 {
		stalls = newSilenceTracker(stallWarning)
		ticker := time.NewTicker(stalls.period)
		defer ticker.Stop()
		stallC = ticker.C
	}
	finish := func() {
		silent, count := time.Duration(0), 0
		if stalls != nil {
			stalls.finish(time.Now())
			silent, count = stalls.total, stalls.stalls
		}
		writer.Flush()
		reportRecord(output, fields, frames, missing, repeated, invalid,
			firstTick, previousTick, tickIndex >= 0, count, silent,
			reboots, link.Stats(), time.Since(started))
	}

	for {
		select {
		case frame := <-link.Frames():
			if level, ok := levels[frame.MessageID]; ok {
				// 日志帧不进 CSV，但必须回显：「boot reset=...」这类
				// 启动诊断只在日志里出现，混在记录过程中才能和 CSV 对齐。
				notes.write(formatLogEcho(frame, level))
				continue
			}
			if frame.MessageID != wanted {
				continue
			}
			if len(frame.Payload) != payloadSize {
				invalid++
				continue
			}
			values := session.DecodeTelemetryFields(fields, frame.Payload)
			if values == nil {
				invalid++
				continue
			}
			hostUS := uint64(time.Since(started) / time.Microsecond)
			// 设备时间回退说明板子重启过；此时主机侧空窗的长度是
			// 区分「卡死等看门狗」和「电气复位」的唯一线索。
			before := reboots.previousTimeUS
			gap, restarted := reboots.observe(frame.TimeUS, hostUS)
			if restarted {
				notes.write(fmt.Sprintf(
					"设备重启: 第 %d 次, time_us %.3f s → %.3f s, 主机侧空窗 %.3f s",
					reboots.count, float64(before)/1e6,
					float64(frame.TimeUS)/1e6, gap.Seconds()))
			}
			if tickIndex >= 0 {
				tick, ok := telemetryUnsigned(values[tickIndex].Value)
				if !ok {
					invalid++
					continue
				}
				switch {
				case frames == 0:
					firstTick = tick
				case restarted:
					// 重启后周期序号从头开始，这段跳跃不是丢帧。
				default:
					switch step := (tick - previousTick) & tickMask; step {
					case 0:
						repeated++
					case 1:
					default:
						if frames == 1 {
							// 首帧到第二帧之间是串口打开到数据流动
							// 起来的启动延迟，单独提示，不当作丢帧。
							notes.write(fmt.Sprintf(
								"启动期: 首帧之后 %.1f s 才开始连续接收，不计入缺帧",
								float64(step)*0.001))
						} else {
							missing += int(step) - 1
						}
					}
				}
				previousTick = tick
			}
			row := formatTelemetryRow(frame.TimeUS, hostUS, fields, values)
			if err := writer.Write(row); err != nil {
				return err
			}
			frames++
			if stalls != nil {
				now := time.Now()
				if resumed, ok := stalls.onFrame(now); ok {
					notes.write(fmt.Sprintf(
						"静默恢复: 中断 %.1f s 后收到帧（第 %d 次, 累计 %.1f s）",
						resumed.Seconds(), stalls.stalls, stalls.total.Seconds()))
				}
			}
			if frames%512 == 0 {
				writer.Flush()
			}
		case err := <-link.Errors():
			writer.Flush()
			return err
		case <-link.Done():
			writer.Flush()
			return errors.New("串口已断开")
		case <-deadline:
			finish()
			return nil
		case <-ctx.Done():
			finish()
			return nil
		case <-stallC:
			if message, warn := stalls.onTick(time.Now()); warn {
				notes.write(message)
			}
		}
	}
}

// sidecar 把日志帧与静默提示同时写到 stderr 和 CSV 旁的 .log 文件，
// 这样一次采集就能自带启动诊断，不必依赖终端是否被保存。
type sidecar struct {
	file *os.File
}

// openSidecar 打开 path 用于追加记录；失败时只提示，不影响 CSV 采集。
func openSidecar(path string) *sidecar {
	file, err := os.Create(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法写日志文件 %s: %v（只回显到终端）\n", path, err)
		return &sidecar{}
	}
	return &sidecar{file: file}
}

func (s *sidecar) write(line string) {
	fmt.Fprintln(os.Stderr, line)
	if s.file != nil {
		if _, err := fmt.Fprintln(s.file, line); err != nil {
			_ = s.file.Close()
			s.file = nil
		}
	}
}

func (s *sidecar) close() {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
}

// rebootStats 按设备时间回退检测板子重启，并累计主机侧空窗。
//
// time_us 是设备上电后的计时，重启后归零，因此一帧的设备时间小于上一帧
// 就说明中间重启过；而同一时刻主机侧过去了多久，正好是重启前卡住的时间加
// 上复位到首帧的时间：卡死等看门狗会留下 1.8-3.8 s，电气复位只有 0.3 s
// 量级。这是不需要额外硬件就能区分两者的唯一线索。
type rebootStats struct {
	count          int
	total          time.Duration
	max            time.Duration
	previousTimeUS uint64
	lastHostUS     uint64
	seen           bool
}

// observe 记录一帧的（设备时间, 主机时间）并返回本次重启的主机侧空窗。
func (s *rebootStats) observe(timeUS, hostUS uint64) (time.Duration, bool) {
	rebooted := s.seen && timeUS < s.previousTimeUS
	gap := time.Duration(0)
	if rebooted {
		gap = time.Duration(hostUS-s.lastHostUS) * time.Microsecond
		s.count++
		s.total += gap
		if gap > s.max {
			s.max = gap
		}
	}
	s.previousTimeUS = timeUS
	s.lastHostUS = hostUS
	s.seen = true
	return gap, rebooted
}

// formatLogEcho 把日志帧格式化为一行回显：设备时间、等级、正文。
func formatLogEcho(frame protocol.Frame, level string) string {
	text := strings.TrimRight(string(frame.Payload), "\x00\r\n")
	return fmt.Sprintf("%s [%s] %s", utils.FormatDeviceTime(frame.TimeUS), level,
		text)
}

// stallWarningDefault 是静默告警的默认阈值：1 kHz 遥测下 1 秒就是 1000 帧，
// 远超链路抖动，说明固件或链路已经停发。
const stallWarningDefault = time.Second

// stallRepeatWindows 是长静默期间重复提醒的间隔，以阈值的倍数计。
const stallRepeatWindows = 10

// silenceTracker 统计遥测帧流的中断次数与累计时长，用来发现长时间采集里
// 不报错的链路空窗。它只产生计数和提示文案，不参与 CSV 写出。
type silenceTracker struct {
	threshold time.Duration
	period    time.Duration
	lastFrame time.Time
	since     time.Time
	nextWarn  time.Time
	stalls    int
	total     time.Duration
}

func newSilenceTracker(threshold time.Duration) *silenceTracker {
	period := threshold / 2
	if period < 100*time.Millisecond {
		period = 100 * time.Millisecond
	}
	return &silenceTracker{threshold: threshold, period: period}
}

// onFrame 记录一帧的到达时刻；若刚结束一段静默，返回该段时长。
func (s *silenceTracker) onFrame(now time.Time) (time.Duration, bool) {
	resumed := time.Duration(0)
	found := false
	if !s.since.IsZero() {
		resumed = now.Sub(s.since)
		s.total += resumed
		s.since = time.Time{}
		s.nextWarn = time.Time{}
		found = true
	}
	s.lastFrame = now
	return resumed, found
}

// onTick 判断当前时刻是否需要告警：进入静默时提示一次，之后每
// stallRepeatWindows 个阈值重复一次，避免长静默只留一行。
func (s *silenceTracker) onTick(now time.Time) (string, bool) {
	if s.lastFrame.IsZero() {
		return "", false
	}
	silence := now.Sub(s.lastFrame)
	if silence < s.threshold {
		return "", false
	}
	if s.since.IsZero() {
		s.since = s.lastFrame
		s.stalls++
		s.nextWarn = now.Add(stallRepeatWindows * s.threshold)
		return fmt.Sprintf("静默告警: 已 %.1f s 未收到遥测帧（第 %d 次, 累计 %.1f s）",
			silence.Seconds(), s.stalls, s.total.Seconds()), true
	}
	if now.Before(s.nextWarn) {
		return "", false
	}
	s.nextWarn = now.Add(stallRepeatWindows * s.threshold)
	return fmt.Sprintf("静默持续: 已 %.1f s 未收到遥测帧", silence.Seconds()), true
}

// finish 把仍未结束的静默计入累计，供结束总结使用。
func (s *silenceTracker) finish(now time.Time) {
	if s.since.IsZero() {
		return
	}
	s.total += now.Sub(s.since)
	s.since = time.Time{}
}

// telemetryKind 返回整数字段的字节数与是否有符号；float32 视为有符号。
func telemetryKind(typeName string) (size int, signed bool) {
	switch typeName {
	case "int8":
		return 1, true
	case "uint8":
		return 1, false
	case "int16":
		return 2, true
	case "uint16":
		return 2, false
	case "int32":
		return 4, true
	case "uint32":
		return 4, false
	case "float32":
		return 4, true
	default:
		return 0, false
	}
}

// formatTelemetryRow 把一帧解码结果转成 CSV 行；前两列是设备时间与主机
// 接收时间，浮点保留 6 位小数。
func formatTelemetryRow(timeUS, hostUS uint64, fields []config.TelemetryField,
	values []session.TelemetryValue) []string {
	row := make([]string, 0, len(values)+2)
	row = append(row, strconv.FormatUint(timeUS, 10),
		strconv.FormatUint(hostUS, 10))
	for index, value := range values {
		typeName := ""
		if index < len(fields) {
			typeName = fields[index].TypeName
		}
		switch typeName {
		case "float32":
			row = append(row, strconv.FormatFloat(value.Value, 'f', 6, 64))
		case "int8", "int16", "int32":
			row = append(row, strconv.FormatInt(int64(value.Value), 10))
		default:
			row = append(row, strconv.FormatUint(uint64(value.Value), 10))
		}
	}
	return row
}

// telemetryUnsigned 把解码值还原成无符号整数；越界时返回 false。
func telemetryUnsigned(value float64) (uint64, bool) {
	if value < 0 || value > float64(1<<53) {
		return 0, false
	}
	return uint64(value), true
}

// describeFields 生成 "名称[单位]" 列表，便于确认各列量纲。
func describeFields(fields []config.TelemetryField) string {
	text := ""
	for index, field := range fields {
		if index > 0 {
			text += " "
		}
		text += field.Name
		if field.HasUnits {
			text += "[" + field.Units + "]"
		}
	}
	return text
}

func reportRecord(output string, fields []config.TelemetryField, frames, missing,
	repeated, invalid int, firstTick, lastTick uint64, hasTick bool,
	stalls int, silent time.Duration, reboots rebootStats,
	stats transport.Stats, elapsed time.Duration) {
	rate := 0.0
	if elapsed > 0 {
		rate = float64(frames) / elapsed.Seconds()
	}
	tickText := "未统计（--tick-field 为空）"
	if hasTick {
		tickText = fmt.Sprintf("%d..%d", firstTick, lastTick)
	}
	fmt.Fprintf(os.Stderr,
		"记录完成: %s\n  帧数 %d, 采样率 %.1f Hz, 时长 %.1f s\n  "+
			"缺帧 %d, 重复 %d, 无效帧 %d, 解析错误 %d, 链路丢弃 %d\n  "+
			"静默 %d 次, 累计 %.1f s\n  "+
			"设备重启 %d 次, 空窗合计 %.1f s, 最长 %.1f s\n  "+
			"周期序号 %s\n  字段 %s\n",
		output, frames, rate, elapsed.Seconds(), missing, repeated, invalid,
		stats.ParserErrors, stats.DroppedFrames, stalls, silent.Seconds(),
		reboots.count, reboots.total.Seconds(), reboots.max.Seconds(),
		tickText, describeFields(fields))
}

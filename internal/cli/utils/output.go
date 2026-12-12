package utils

import (
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"egaforge/studio/internal/protocol"
)

// varTypeNames 与固件 VarEntry 的类型编码顺序一致。
var varTypeNames = [...]string{"bool", "int8", "uint8", "int16", "uint16", "int32", "uint32", "float32"}

// StdoutIsTTY 判断标准输出是否连接到终端。
func StdoutIsTTY() bool {
	info, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func color(code int, value string) string {
	if !StdoutIsTTY() || os.Getenv("NO_COLOR") != "" {
		return value
	}
	return fmt.Sprintf("\x1b[%dm%s\x1b[0m", code, value)
}

// FormatDeviceTime 把设备微秒时间格式化为 [秒.微秒 s]。
func FormatDeviceTime(timeUS uint64) string {
	return fmt.Sprintf("[%d.%06d s]", timeUS/1_000_000, timeUS%1_000_000)
}

// FormatID 将消息或变量 ID 格式化为两位十六进制。
func FormatID(id uint8) string {
	return fmt.Sprintf("0x%02X", id)
}

func formatSequence(sequence uint8) string {
	return fmt.Sprintf("%03d", sequence)
}

func levelColor(level string) int {
	switch level {
	case "DEBUG":
		return 36
	case "INFO":
		return 32
	case "WARN":
		return 33
	case "ERROR":
		return 31
	default:
		return 35
	}
}

// FormatMonitorMessage 输出一行监视结果；levels 为空时按未知帧打印 HEX。
func FormatMonitorMessage(frame protocol.Frame, levels map[uint8]string) string {
	level := levels[frame.MessageID]
	messageType := level
	if messageType == "" {
		messageType = "FRAME"
	}
	prefix := strings.Join([]string{
		color(2, FormatDeviceTime(frame.TimeUS)),
		color(levelColor(messageType), "["+padRight(messageType, 5)+"]"),
		color(36, "[ID "+FormatID(frame.MessageID)+"]"),
		color(2, "[SEQ "+formatSequence(frame.Sequence)+"]"),
	}, " ") + " │"

	if level != "" {
		text := strings.TrimRight(string(frame.Payload), "\x00\r\n")
		return prefix + " " + text
	}
	lengthTag := color(2, fmt.Sprintf("[LEN %d]", len(frame.Payload)))
	return prefix + " " + lengthTag + " HEX: " + hex.EncodeToString(frame.Payload)
}

// FormatStatus 输出一条带状态标签的提示。
func FormatStatus(status, message string) string {
	code := 36
	switch status {
	case "OK":
		code = 32
	case "WARN":
		code = 33
	case "ERROR":
		code = 31
	case "SKIP":
		code = 90
	}
	return color(code, "["+status+"]") + " " + message
}

// FormatCheck 对齐诊断列表的状态、名称和结果，颜色控制符不计入显示宽度。
func FormatCheck(status, name, result string) string {
	padding := strings.Repeat(" ", max(0, 6-displayWidth(status)))
	return FormatStatus(status, padding+padRight(name, 18)+"  "+result)
}

// FormatVariableType 把类型编码转成可读名称。
func FormatVariableType(variableType protocol.VarType) string {
	if int(variableType) < len(varTypeNames) {
		return varTypeNames[variableType]
	}
	return "unknown"
}

// padRight 按显示宽度右侧补空格；非 ASCII 字符按双宽处理。
func padRight(value string, width int) string {
	current := displayWidth(value)
	if current >= width {
		return value
	}
	return value + strings.Repeat(" ", width-current)
}

func displayWidth(value string) int {
	width := 0
	for _, character := range value {
		code := int(character)
		wide := (code >= 0x1100 && code <= 0x11ff) ||
			(code >= 0x2e80 && code <= 0xa4cf) ||
			(code >= 0xac00 && code <= 0xd7af) ||
			(code >= 0xf900 && code <= 0xfaff) ||
			(code >= 0xfe10 && code <= 0xfe6f) ||
			(code >= 0xff00 && code <= 0xff60) ||
			(code >= 0xffe0 && code <= 0xffe6)
		if wide {
			width += 2
		} else {
			width++
		}
	}
	return width
}

// FormatTable 按显示宽度对齐的简单表格；row 为空时返回空串。
func FormatTable(headers []string, rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	widths := make([]int, len(headers))
	for index, header := range headers {
		widths[index] = displayWidth(header)
	}
	for _, row := range rows {
		for index := range headers {
			if index >= len(row) {
				continue
			}
			if width := displayWidth(row[index]); width > widths[index] {
				widths[index] = width
			}
		}
	}
	formatRow := func(row []string) string {
		cells := make([]string, len(headers))
		for index := range headers {
			cell := ""
			if index < len(row) {
				cell = row[index]
			}
			cells[index] = cell + strings.Repeat(" ", max(0, widths[index]-displayWidth(cell)))
		}
		return strings.TrimRight(strings.Join(cells, "  "), " ")
	}
	separators := make([]string, len(headers))
	for index, width := range widths {
		separators[index] = strings.Repeat("─", width)
	}
	lines := make([]string, 0, len(rows)+2)
	lines = append(lines, formatRow(headers), strings.Join(separators, "──"))
	for _, row := range rows {
		lines = append(lines, formatRow(row))
	}
	return strings.Join(lines, "\n")
}

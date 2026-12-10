package utils

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/src/core/config"
	"egaforge/studio/src/core/protocol"
	"egaforge/studio/src/core/transport"
)

// VarReplyTimeout 对应 TypeScript 版 protocol.ts 的 VAR_REPLY_TIMEOUT_MS。
const VarReplyTimeout = 5 * time.Second

// ConnectionFlags 持有多个通信命令共用的串口参数。
type ConnectionFlags struct {
	port     string
	baudrate int
	timeout  float64
}

// AddConnectionFlags 为命令绑定串口、波特率和超时参数。
func AddConnectionFlags(command *cobra.Command) *ConnectionFlags {
	flags := &ConnectionFlags{}
	command.Flags().StringVar(&flags.port, "port", "", "串口路径或 COM 端口；未指定时使用配置或自动探测")
	command.Flags().IntVar(&flags.baudrate, "baudrate", 0, "串口波特率")
	command.Flags().Float64Var(&flags.timeout, "timeout", 0, "串口响应超时秒数")
	return flags
}

// ConnectionOptions 是结合命令参数、环境变量和工程配置得到的连接选项。
type ConnectionOptions struct {
	Port     string
	Baudrate int
	Timeout  float64
}

// Resolve 按原有优先级合并连接选项，显式参数优先于环境变量和配置。
func (flags *ConnectionFlags) Resolve(command *cobra.Command, cfg *config.Config) ConnectionOptions {
	options := ConnectionOptions{Baudrate: 115200, Timeout: 0.1}
	host := cfg.Host()

	if flags.port != "" {
		options.Port = flags.port
	} else if fromEnvironment := os.Getenv("EGA_PORT"); fromEnvironment != "" {
		options.Port = fromEnvironment
	} else if value, ok := configAsString(host, "port"); ok {
		options.Port = value
	}

	if command.Flags().Changed("baudrate") {
		options.Baudrate = flags.baudrate
	} else if value, ok := configAsNumber(host, "baudrate"); ok {
		options.Baudrate = int(value)
	}

	if command.Flags().Changed("timeout") {
		options.Timeout = flags.timeout
	} else if value, ok := configAsNumber(host, "timeout"); ok {
		options.Timeout = value
	}
	return options
}

// OpenDebugSerial 打开 Debug 串口；端口来自 --port、EGA_PORT 或配置的 host.port。
func OpenDebugSerial(command *cobra.Command, cfg *config.Config, flags *ConnectionFlags) (*transport.Serial, error) {
	options := flags.Resolve(command, cfg)
	if options.Port == "" {
		return nil, errors.New("未指定串口；请使用 --port 或设置 EGA_PORT")
	}
	return transport.Open(transport.Options{Port: options.Port, Baudrate: options.Baudrate})
}

// SendAndReceive 发送一帧并收集回复，直到 match 命中或超时。
func SendAndReceive(
	link *transport.Serial,
	frame protocol.Frame,
	timeout time.Duration,
	match func(protocol.Frame) bool,
) ([]protocol.Frame, error) {
	if err := link.Send(frame); err != nil {
		return nil, err
	}
	messages := make([]protocol.Frame, 0, 8)
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case received := <-link.Frames():
			messages = append(messages, received)
			if match != nil && match(received) {
				return messages, nil
			}
		case err := <-link.Errors():
			return messages, err
		case <-link.Done():
			return messages, errors.New("串口已断开")
		case <-timer.C:
			return messages, nil
		}
	}
}

// ParseVariableID 解析十进制或带进制前缀的变量 ID。
func ParseVariableID(raw string) (uint8, error) {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 0, 32)
	if err != nil || value < 1 || value > 0xff {
		return 0, errors.New("变量 ID 必须是 0x01 到 0xff 的整数")
	}
	return uint8(value), nil
}

// ParseVariableValue 按类型解析命令行里的变量值。
func ParseVariableValue(variableType protocol.VarType, raw string) (any, error) {
	switch variableType {
	case protocol.TypeBool:
		return strconv.ParseBool(strings.TrimSpace(raw))
	case protocol.TypeFloat32:
		value, err := strconv.ParseFloat(strings.TrimSpace(raw), 32)
		return float32(value), err
	case protocol.TypeInt8, protocol.TypeInt16, protocol.TypeInt32:
		return strconv.ParseInt(strings.TrimSpace(raw), 10, 32)
	case protocol.TypeUint8, protocol.TypeUint16, protocol.TypeUint32:
		return strconv.ParseUint(strings.TrimSpace(raw), 10, 32)
	default:
		return nil, errors.New("不支持的变量类型")
	}
}

// configAsString 读取配置里的字符串字段。
func configAsString(mapping *config.Map, key string) (string, bool) {
	value, ok := mapping.Get(key)
	if !ok {
		return "", false
	}
	text, isString := value.(string)
	return text, isString
}

// configAsNumber 读取配置里的数值字段。
func configAsNumber(mapping *config.Map, key string) (float64, bool) {
	value, ok := mapping.Get(key)
	if !ok {
		return 0, false
	}
	switch typed := value.(type) {
	case int64:
		return float64(typed), true
	case float64:
		return typed, true
	default:
		return 0, false
	}
}

package config

import (
	"fmt"
	"math"
	"strconv"
)

// Config 是一个已加载的目标配置。
type Config struct {
	Root         string
	Path         string
	Target       string
	Variant      string
	GeneratedDir string
	Values       *Map
	manifest     *Manifest // 生成前核对所有目标的配置路径，沿用加载时的清单快照。
}

// ResolvedVariant 返回规范化的固件变体名称，未设置时默认返回 competition。
func (c *Config) ResolvedVariant() string {
	if c == nil || c.Variant == "" {
		return VariantCompetition
	}
	return c.Variant
}

// IsBench 判断当前目标配置是否属于 bench 固件变体。
func (c *Config) IsBench() bool {
	if c == nil {
		return false
	}
	return c.ResolvedVariant() == VariantBench
}

// Error 是一条配置校验问题。
type Error struct {
	Path    string
	Message string
}

func (e Error) Error() string {
	return e.Path + ": " + e.Message
}

// ConfigError 表示配置无法加载或保存。
type ConfigError struct {
	Message string
}

func (e *ConfigError) Error() string {
	return e.Message
}

// Ports 是允许的板级端口集合。
var Ports = map[string]struct{}{
	"can1": {}, "can2": {}, "can3": {},
	"uart1": {}, "uart2": {}, "uart3": {}, "uart5": {}, "uart7": {}, "uart10": {},
}

// CanPorts 与 UartPorts 按前缀从 Ports 派生。
var (
	CanPorts  = filterPorts("can")
	UartPorts = filterPorts("uart")
)

// DeviceTypes 是允许的设备类型。
var DeviceTypes = map[string]struct{}{
	"dji_motor_group": {}, "dm_motor": {}, "fsi6x": {}, "dt7": {}, "vt13": {},
	"board_comm_can": {}, "board_comm_uart": {}, "usb": {}, "referee": {},
	"bmi088": {}, "custom": {},
}

// DjiModels 与 DmModels 是允许的电机型号。
var (
	DjiModels = map[string]struct{}{"m2006": {}, "m3508": {}, "gm6020": {}}
	DmModels  = map[string]struct{}{"dm8009p": {}, "dm6248p": {}, "dm3507": {}, "dm4310": {}, "dm4340p": {}}
)

// DjiFrame 描述一个 DJI 电机控制帧的落点：帧内第 i 个槽位只能驱动反馈
// ID 为 Base+i 的电机，槽位数随帧不同。
type DjiFrame struct {
	Base  int64
	Slots int64
}

// DjiCommandFrames 把控制帧 CAN ID 映射到它覆盖的反馈 ID 区间。控制帧的
// 字节顺序就是物理槽位顺序，rx_ids 的位置不能自由排列。
var DjiCommandFrames = map[int64]DjiFrame{
	0x200: {Base: 0x201, Slots: 4}, // C620/C610 电流控制，ESC 1-4
	0x1ff: {Base: 0x205, Slots: 4}, // C620/C610 电流控制或 GM6020 电压控制，5-8
	0x1fe: {Base: 0x205, Slots: 4}, // GM6020 电流控制，5-8（电机 1-4）
	0x2ff: {Base: 0x209, Slots: 3}, // GM6020 电压控制，电机 5-7
	0x2fe: {Base: 0x209, Slots: 3}, // GM6020 电流控制，电机 5-7
}

// DjiModelFrames 是各型号可用的控制帧。
var DjiModelFrames = map[string][]int64{
	"m2006":  {0x200, 0x1ff},
	"m3508":  {0x200, 0x1ff},
	"gm6020": {0x1ff, 0x1fe, 0x2ff, 0x2fe},
}

// WatchdogDefaultsMs 是各设备类型的默认看门狗超时。
var WatchdogDefaultsMs = map[string]int64{
	"dji_motor_group": 200,
	"dm_motor":        500,
	"fsi6x":           200,
	"dt7":             100,
	"vt13":            100,
	"board_comm_can":  200,
	"board_comm_uart": 200,
	"usb":             500,
	"referee":         500,
	"custom":          200,
}

// CanFilterCapacity 是每个 CAN 端口的接收过滤器容量。
const CanFilterCapacity = 6

func filterPorts(prefix string) map[string]struct{} {
	result := make(map[string]struct{})
	for port := range Ports {
		if len(port) >= len(prefix) && port[:len(prefix)] == prefix {
			result[port] = struct{}{}
		}
	}
	return result
}

// DefaultWatchdog 返回设备类型的默认看门狗超时。
func DefaultWatchdog(deviceType string) int64 {
	if value, exists := WatchdogDefaultsMs[deviceType]; exists {
		return value
	}
	return 200
}

// Devices 返回 devices 映射。
func (c *Config) Devices() *Map {
	if c == nil {
		return nil
	}
	value, _ := c.Values.Get("devices")
	return object(value)
}

// Debug 返回 debug 映射。
func (c *Config) Debug() *Map {
	if c == nil {
		return nil
	}
	value, _ := c.Values.Get("debug")
	return object(value)
}

// asInt 判断值是否为整数（含 1.0 这类可精确表示的浮点），对齐 Number.isInteger。
func asInt(value any) (int64, bool) {
	switch typed := value.(type) {
	case int64:
		return typed, true
	case float64:
		if math.IsNaN(typed) || math.IsInf(typed, 0) {
			return 0, false
		}
		if typed != math.Trunc(typed) || math.Abs(typed) > 1<<53 {
			return 0, false
		}
		return int64(typed), true
	default:
		return 0, false
	}
}

// asNumber 把整数或浮点值统一成 float64。
func asNumber(value any) (float64, bool) {
	switch typed := value.(type) {
	case int64:
		return float64(typed), true
	case float64:
		return typed, true
	default:
		return 0, false
	}
}

// asString 只在值确实是字符串时返回。
func asString(value any) (string, bool) {
	text, ok := value.(string)
	return text, ok
}

// textOf 对齐 TypeScript 的 String(value)；值缺失时调用方应传入 present=false。
func textOf(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case string:
		return typed
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		if typed {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(typed)
	}
}

// textOrUndefined 对齐 TypeScript 对缺失键使用 String(undefined) 的结果。
func textOrUndefined(value any, present bool) string {
	if !present {
		return "undefined"
	}
	return textOf(value)
}

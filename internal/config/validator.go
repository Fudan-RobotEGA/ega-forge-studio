package config

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const memberNamePattern = `^[A-Za-z_][A-Za-z0-9_]*$`

var memberName = regexp.MustCompile(memberNamePattern)

var cppKeywords = buildKeywordSet(`
  alignas alignof and and_eq asm atomic_cancel atomic_commit atomic_noexcept auto
  bitand bitor bool break case catch char char8_t char16_t char32_t class compl
  concept const consteval constexpr constinit const_cast continue co_await co_return
  co_yield decltype default delete do double dynamic_cast else enum explicit export
  extern false float for friend goto if import inline int long module mutable namespace
  new noexcept not not_eq nullptr operator or or_eq private protected public register
  reinterpret_cast requires return short signed sizeof static static_assert static_cast
  struct switch synchronized template this thread_local throw true try typedef typeid
  typename union unsigned using virtual void volatile wchar_t while xor xor_eq
  Params
`)

func buildKeywordSet(source string) map[string]struct{} {
	result := make(map[string]struct{})
	for _, word := range strings.Fields(source) {
		result[word] = struct{}{}
	}
	return result
}

func isMemberName(value string) bool {
	if !memberName.MatchString(value) {
		return false
	}
	_, reserved := cppKeywords[value]
	return !reserved
}

// protocolFieldSizes 是设备协议字段的类型宽度。
var protocolFieldSizes = map[string]int64{
	"bool": 1, "int8": 1, "uint8": 1, "int16": 2, "uint16": 2,
	"int32": 4, "uint32": 4, "float32": 4,
}

type variableType struct {
	minimum float64
	maximum float64
	integer bool
}

var variableTypes = map[string]variableType{
	"bool":    {minimum: 0, maximum: 1, integer: true},
	"int8":    {minimum: -0x80, maximum: 0x7f, integer: true},
	"uint8":   {minimum: 0, maximum: 0xff, integer: true},
	"int16":   {minimum: -0x8000, maximum: 0x7fff, integer: true},
	"uint16":  {minimum: 0, maximum: 0xffff, integer: true},
	"int32":   {minimum: -0x80000000, maximum: 0x7fffffff, integer: true},
	"uint32":  {minimum: 0, maximum: 0xffffffff, integer: true},
	"float32": {minimum: -3.402823466e38, maximum: 3.402823466e38, integer: false},
}

// 类型名的列出顺序必须与 TypeScript 的对象声明顺序一致，否则错误文案会不同。
var (
	protocolFieldTypeOrder = []string{"bool", "int8", "uint8", "int16", "uint16", "int32", "uint32", "float32"}
	variableTypeOrder      = []string{"bool", "int8", "uint8", "int16", "uint16", "int32", "uint32", "float32"}
	telemetryTypeOrder     = []string{"int8", "uint8", "int16", "uint16", "int32", "uint32", "float32"}
)

func sortedKeysOf(values map[string]int64) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func itod(value int64) string {
	return strconv.FormatInt(value, 10)
}

func add(errors *[]Error, path, message string) {
	*errors = append(*errors, Error{Path: path, Message: message})
}

func checkFields(errors *[]Error, value *Map, path string, allowed ...string) {
	accepted := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		accepted[key] = struct{}{}
	}
	for _, key := range value.Keys() {
		if _, ok := accepted[key]; !ok {
			add(errors, path+"."+key, "不支持的配置字段")
		}
	}
}

func checkCanID(errors *[]Error, value any, label string, allowZero bool) {
	id, ok := asInt(value)
	if !ok || id < 0 || id > 0x7ff || (!allowZero && id == 0) {
		add(errors, label, "必须是 0x000 到 0x7ff 的 CAN ID，且不能为 0")
	}
}

func checkMessageID(errors *[]Error, value any, label string) {
	id, ok := asInt(value)
	if !ok || id < 0 || id > 0xff {
		add(errors, label, "必须是 0x00 到 0xff 的整数")
	}
}

func mustGet(mapping *Map, key string) any {
	value, _ := mapping.Get(key)
	return value
}

// Validate 校验配置并返回全部问题，顺序与 TypeScript 实现一致。
func Validate(config *Config) []Error {
	errors := make([]Error, 0, 8)
	values := config.Values

	knownTopLevel := map[string]struct{}{
		"schema_version": {}, "host": {}, "safety": {}, "devices": {},
		"debug": {}, "variables": {}, "daq": {}, "overrides": {}, "fsm": {},
	}
	for _, key := range values.Keys() {
		if _, ok := knownTopLevel[key]; !ok {
			add(&errors, key, "不支持的配置字段；发布版本不接受私有配置")
		}
	}
	if schemaVersion, ok := asInt(mustGet(values, "schema_version")); !ok || schemaVersion != 1 {
		add(&errors, "schema_version", "必须为 1")
	}

	host := object(mustGet(values, "host"))
	if values.Has("host") && host == nil {
		add(&errors, "host", "必须是对象")
	}
	if host != nil {
		checkFields(&errors, host, "host", "port", "baudrate", "timeout")
	}

	if values.Has("safety") {
		safety := object(mustGet(values, "safety"))
		if safety == nil {
			add(&errors, "safety", "必须是对象")
		} else {
			checkFields(&errors, safety, "safety", "master_enable", "recovery")
			if safety.Has("master_enable") {
				if _, ok := mustGet(safety, "master_enable").(bool); !ok {
					add(&errors, "safety.master_enable", "必须是布尔值")
				}
			}
			if safety.Has("recovery") {
				recovery := object(mustGet(safety, "recovery"))
				if recovery == nil {
					add(&errors, "safety.recovery", "必须是对象")
				} else {
					checkFields(&errors, recovery, "safety.recovery",
						"max_offline_ms", "drain_cycles")
					if recovery.Has("max_offline_ms") {
						value, ok := asInt(mustGet(recovery, "max_offline_ms"))
						if !ok || value < 1 || value > 600000 {
							add(&errors, "safety.recovery.max_offline_ms",
								"必须是 1 到 600000 之间的整数")
						}
					}
					if recovery.Has("drain_cycles") {
						value, ok := asInt(mustGet(recovery, "drain_cycles"))
						if !ok || value < 1 || value > 65534 {
							add(&errors, "safety.recovery.drain_cycles",
								"必须是 1 到 65534 之间的整数")
						}
					}
				}
			}
		}
	}

	devices := object(mustGet(values, "devices"))
	if values.Has("devices") && devices == nil {
		add(&errors, "devices", "必须是对象")
	}
	usedIDs := map[string]string{}
	if devices != nil {
		usbLinks := make([]string, 0, 1)
		imuSensors := make([]string, 0, 1)
		identifiers := map[string]string{}
		for _, entry := range devices.Entries() {
			device := object(entry.Value)
			if device == nil {
				add(&errors, "devices."+entry.Key, "必须是对象")
				continue
			}
			identifier := cppIdentifier(entry.Key)
			if previous, exists := identifiers[identifier]; exists {
				add(&errors, "devices."+entry.Key, "生成的标识符 "+identifier+" 与设备 "+previous+" 冲突")
			} else {
				identifiers[identifier] = entry.Key
			}
			checkDevice(&errors, entry.Key, device, usedIDs)
			switch deviceType, _ := asString(mustGet(device, "type")); deviceType {
			case "usb":
				usbLinks = append(usbLinks, entry.Key)
			case "bmi088":
				imuSensors = append(imuSensors, entry.Key)
			}
		}
		if len(usbLinks) > 1 {
			add(&errors, "devices", "USB CDC 只有一个物理链路，不能配置多个实例: "+strings.Join(usbLinks, ", "))
		}
		if len(imuSensors) > 1 {
			add(&errors, "devices", "BMI088 只有一个板上传感器，不能配置多个实例: "+strings.Join(imuSensors, ", "))
		}
	}

	filterCount := map[string]int64{}
	if devices != nil {
		for _, entry := range devices.Entries() {
			device := object(entry.Value)
			if device == nil {
				continue
			}
			port, _ := asString(mustGet(device, "port"))
			if _, isCan := CanPorts[port]; port == "" || !isCan {
				continue
			}
			count := int64(0)
			if ids, isSequence := mustGet(device, "rx_ids").([]any); isSequence {
				for _, id := range ids {
					if value, ok := asInt(id); !ok || value != 0 {
						count++
					}
				}
			} else if !device.Has("rx_id") {
				count = 0
			} else {
				if value, ok := asInt(mustGet(device, "rx_id")); !ok || value != 0 {
					count = 1
				}
			}
			filterCount[port] += count
		}
	}
	for _, port := range sortedKeysOf(filterCount) {
		if filterCount[port] > CanFilterCapacity {
			add(&errors, "devices", port+" 接收 ID 数量 "+itod(filterCount[port])+" 超过 Filter 容量 "+itod(CanFilterCapacity))
		}
	}

	debug := config.Debug()
	if values.Has("debug") && object(mustGet(values, "debug")) == nil {
		add(&errors, "debug", "必须是对象")
	}
	checkFields(&errors, debug, "debug", "enabled", "port", "log", "telemetry", "vartable", "messages", "telemetry_fields")
	if debug != nil && debug.Has("port") {
		port, _ := asString(mustGet(debug, "port"))
		if _, ok := UartPorts[port]; !ok {
			add(&errors, "debug.port", "必须是 UART 端口")
		}
	}
	messages := object(mustGet(debug, "messages"))
	seenMessages := map[int64]string{}
	if messages != nil {
		for _, entry := range messages.Entries() {
			label := "debug.messages." + entry.Key
			checkMessageID(&errors, entry.Value, label)
			if id, ok := asInt(entry.Value); ok {
				if previous, exists := seenMessages[id]; exists {
					add(&errors, label, "与 "+previous+" 重复")
				} else {
					seenMessages[id] = label
				}
			}
		}
	}

	telemetryFields := object(mustGet(debug, "telemetry_fields"))
	if debug != nil && debug.Has("telemetry_fields") && telemetryFields == nil {
		add(&errors, "debug.telemetry_fields", "必须是对象")
	}
	if telemetryFields != nil {
		if telemetryFields.Len() > 16 {
			add(&errors, "debug.telemetry_fields", "最多支持 16 个字段")
		}
		payloadSize := int64(0)
		sizes := map[string]int64{
			"int8": 1, "uint8": 1, "int16": 2, "uint16": 2, "int32": 4, "uint32": 4, "float32": 4,
		}
		for _, entry := range telemetryFields.Entries() {
			label := "debug.telemetry_fields." + entry.Key
			field := object(entry.Value)
			if !isMemberName(entry.Key) {
				add(&errors, label, "字段名必须是可用的 C++ 成员名")
			}
			if field == nil {
				add(&errors, label, "必须是对象")
				continue
			}
			checkFields(&errors, field, label, "type", "units", "description")
			typeName, _ := asString(mustGet(field, "type"))
			if size, ok := sizes[typeName]; ok {
				payloadSize += size
			} else {
				add(&errors, label+".type", "遥测字段类型无效，可选: "+strings.Join(telemetryTypeOrder, ", "))
			}
			for _, key := range []string{"units", "description"} {
				if field.Has(key) {
					if _, ok := asString(mustGet(field, key)); !ok {
						add(&errors, label+"."+key, "必须是字符串")
					}
				}
			}
		}
		if payloadSize > 64 {
			add(&errors, "debug.telemetry_fields", "字段编码后为 "+itod(payloadSize)+" 字节，超过 Debug payload 上限 64 字节")
		}
	}

	checkVariables(&errors, mustGet(values, "variables"), values.Has("variables"))

	if host != nil && host.Has("baudrate") {
		baudrate, ok := asInt(mustGet(host, "baudrate"))
		if !ok || baudrate <= 0 {
			add(&errors, "host.baudrate", "必须是正整数")
		}
	}
	if host != nil && host.Has("timeout") {
		timeout, ok := asNumber(mustGet(host, "timeout"))
		if !ok || !(timeout > 0) {
			add(&errors, "host.timeout", "必须是正数")
		}
	}

	daq := object(mustGet(values, "daq"))
	if values.Has("daq") && daq == nil {
		add(&errors, "daq", "必须是对象")
	}
	if daq != nil {
		checkFields(&errors, daq, "daq", "port", "block_bytes", "default_rate_hz", "max_rate_hz")
		port, _ := asString(mustGet(daq, "port"))
		if _, isUart := UartPorts[port]; !isUart && port != "usb" {
			add(&errors, "daq.port", "必须是 usb 或 UART 端口")
		} else if port != "" && port == config.DebugPort() {
			add(&errors, "daq.port", "不能与 debug.port 使用同一端口")
		}
		blockBytes, ok := asInt(mustGet(daq, "block_bytes"))
		if !ok || blockBytes < 32 || blockBytes > 236 {
			add(&errors, "daq.block_bytes", "必须是 32 到 236 之间的整数")
		}
		maxRate, maxOK := asInt(mustGet(daq, "max_rate_hz"))
		if !maxOK || maxRate < 1 || maxRate > 4000 {
			add(&errors, "daq.max_rate_hz", "必须是 1 到 4000 之间的整数")
		}
		defaultRate, defaultOK := asInt(mustGet(daq, "default_rate_hz"))
		if !defaultOK || defaultRate < 1 {
			add(&errors, "daq.default_rate_hz", "必须是正整数")
		} else if maxOK && maxRate >= 1 && defaultRate > maxRate {
			add(&errors, "daq.default_rate_hz", "不能大于 max_rate_hz")
		}
	}

	overrides := object(mustGet(values, "overrides"))
	if values.Has("overrides") && overrides == nil {
		add(&errors, "overrides", "必须是对象")
	}
	for _, entry := range overrides.Entries() {
		override := object(entry.Value)
		if override == nil {
			add(&errors, "overrides."+entry.Key, "必须是对象")
			continue
		}
		checkFields(&errors, override, "overrides."+entry.Key, "file", "match", "value", "base_value", "reason")
		for _, field := range []string{"file", "match", "value"} {
			if !override.Has(field) {
				add(&errors, "overrides."+entry.Key+"."+field, "缺少字段")
			}
		}
	}

	checkFsm(&errors, config)

	return errors
}

// fsmNamePattern 匹配状态机名字：它同时是文件名、命名空间名与头文件名。
var fsmNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// ValidFsmName 校验文件名格式；保留名 robots 可由编辑器列出并移除旧引用。
func ValidFsmName(name string) bool { return fsmNamePattern.MatchString(name) }

// checkFsm 校验目标显式引用的状态机：名字合法、文件存在、图能解析。
//
// 应用侧的接线不在这里查：它是配置与固件之间的一致性，不是配置本身对不对。
// 混进 Validate 会把生成也堵死——生成器要先跑才补得出接线。
func checkFsm(errors *[]Error, config *Config) {
	if !config.Values.Has("fsm") {
		return
	}
	items := sequence(mustGet(config.Values, "fsm"))
	if items == nil {
		add(errors, "fsm", "必须是列表")
		return
	}
	if config.IsBench() && len(items) > 0 {
		add(errors, "fsm", "仅竞赛目标可引用状态机")
		return
	}
	seen := map[string]bool{}
	for _, item := range items {
		name, ok := asString(item)
		if !ok {
			add(errors, "fsm", "列表元素必须是状态机名字")
			continue
		}
		if !ValidFsmName(name) {
			add(errors, "fsm."+name, "名字只能是小写字母、数字和下划线，且以字母开头")
			continue
		}
		if name == "robots" {
			add(errors, "fsm", "robots 与状态机聚合头 fsm_robots_generated.hpp 冲突，请使用其他名称")
			continue
		}
		if seen[name] {
			add(errors, "fsm."+name, "重复引用")
			continue
		}
		seen[name] = true
		if err := CheckProjectPath(config.Root, "config/fsm/"+name+FsmFileExtension); err != nil {
			add(errors, "fsm."+name, err.Error())
			continue
		}
		path := FsmFilePath(config.Root, name)
		if _, statErr := os.Stat(path); statErr != nil {
			add(errors, "fsm."+name, "状态机文件不存在: "+
				filepath.ToSlash(filepath.Join("config", FsmDirectory, name+FsmFileExtension)))
			continue
		}
		if _, parseErr := ParseFsmFile(path); parseErr != nil {
			add(errors, "fsm."+name, parseErr.Error())
		}
	}
}

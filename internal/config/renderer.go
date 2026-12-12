package config

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// lines 收集输出行，最后用 "\n" 连接——与 TypeScript 版 lines.join("\n") 一致。
type lines struct {
	values []string
}

func (l *lines) push(values ...string) {
	l.values = append(l.values, values...)
}

func (l *lines) pushf(format string, arguments ...any) {
	l.values = append(l.values, fmt.Sprintf(format, arguments...))
}

func (l *lines) String() string {
	return strings.Join(l.values, "\n")
}

var (
	nonIdentifierPattern = regexp.MustCompile(`[^a-zA-Z0-9_]`)
	leadingDigitPattern  = regexp.MustCompile(`^[0-9]`)
	trailingZerosPattern = regexp.MustCompile(`(\.\d*?[1-9])0+$`)
	dotZerosPattern      = regexp.MustCompile(`\.0+$`)
)

func cppIdentifier(value string) string {
	result := nonIdentifierPattern.ReplaceAllString(value, "_")
	if result == "" || leadingDigitPattern.MatchString(result) {
		result = "device_" + result
	}
	return result
}

// pascalCase 把清洗后的标识符转成类名：scale -> Scale，dm_gripper -> DmGripper。
// 自定义设备的类名约定为 ega::app::custom::<PascalCase(实例名)>。
func pascalCase(identifier string) string {
	builder := strings.Builder{}
	for _, part := range strings.Split(identifier, "_") {
		if part == "" {
			continue
		}
		runes := []rune(part)
		builder.WriteRune(unicode.ToUpper(runes[0]))
		builder.WriteString(string(runes[1:]))
	}
	if builder.Len() == 0 {
		return "Device"
	}
	return builder.String()
}

func cppPort(value any) string {
	if text, ok := value.(string); ok {
		return "ega::comm::Port::" + text
	}
	return "ega::comm::Port::invalid"
}

// cppFloat 复刻 TypeScript 版：toPrecision(9)、指数形式原样加 F、否则去掉多余尾零。
func cppFloat(value any) string {
	number := 0.0
	if value != nil {
		if parsed, ok := asNumber(value); ok {
			number = parsed
		}
	}
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return "0.0F"
	}
	text := precision9(number)
	if strings.ContainsAny(text, "eE") {
		return text + "F"
	}
	text = trailingZerosPattern.ReplaceAllString(text, "$1")
	text = dotZerosPattern.ReplaceAllString(text, ".0")
	return text + "F"
}

func precision9(value float64) string {
	if value == 0 {
		if math.Signbit(value) {
			return "-0.00000000"
		}
		return "0.00000000"
	}
	absolute := math.Abs(value)
	exponent := int(math.Floor(math.Log10(absolute)))
	for absolute >= math.Pow(10, float64(exponent+1)) {
		exponent++
	}
	for absolute < math.Pow(10, float64(exponent)) {
		exponent--
	}
	if exponent < -6 || exponent >= 9 {
		return normalizeExponent(strconv.FormatFloat(value, 'e', 8, 64))
	}
	decimals := 8 - exponent
	if decimals < 0 {
		decimals = 0
	}
	return strconv.FormatFloat(value, 'f', decimals, 64)
}

func normalizeExponent(text string) string {
	index := strings.IndexAny(text, "eE")
	if index < 0 {
		return text
	}
	mantissa, exponent := text[:index], text[index+1:]
	sign := ""
	if strings.HasPrefix(exponent, "+") || strings.HasPrefix(exponent, "-") {
		sign, exponent = exponent[:1], exponent[1:]
	}
	exponent = strings.TrimLeft(exponent, "0")
	if exponent == "" {
		exponent = "0"
	}
	return mantissa + "e" + sign + exponent
}

func cppBool(value any) string {
	if truthy(value) {
		return "true"
	}
	return "false"
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case int64:
		return typed != 0
	case float64:
		return typed != 0 && !math.IsNaN(typed)
	case string:
		return typed != ""
	case []any:
		return len(typed) > 0
	case *Map:
		return typed.Len() > 0
	default:
		return false
	}
}

var deviceTypeIncludes = map[string]string{
	"fsi6x":           `#include "device/remote_fsi6x.hpp"`,
	"dt7":             `#include "device/remote_dt7.hpp"`,
	"vt13":            `#include "device/remote_vt13.hpp"`,
	"dji_motor_group": `#include "device/dji_motor.hpp"`,
	"dm_motor":        `#include "device/dm_motor.hpp"`,
	"board_comm_can":  `#include "device/board_comm.hpp"`,
	"board_comm_uart": `#include "device/board_comm.hpp"`,
	"usb":             `#include "device/usb_link.hpp"`,
	"referee":         `#include "device/referee.hpp"`,
	"bmi088":          `#include "device/imu.hpp"`,
}

type robotFragments struct {
	members      []string
	constructors []string
	init         []string
	update       []string
	tick         []string
}

func buildRobotFragments(config *Config) robotFragments {
	namespace := "ega::generated::device_config_ega"
	if config.IsBench() {
		namespace = "ega::generated::device_config_bench"
	}
	fragments := robotFragments{}
	for _, entry := range config.Devices().Entries() {
		device := object(entry.Value)
		if device == nil {
			continue
		}
		identifier := cppIdentifier(entry.Key)
		member := identifier + "_"
		configName := namespace + "::" + identifier
		deviceType := getString(device, "type")

		var className, constructor string
		switch deviceType {
		case "fsi6x":
			className = "ega::device::remote_fsi6x::Fsi6x"
			constructor = member + "(" + configName + "::port, " + configName + "::watchdog_timeout_ms)"
		case "dt7":
			className = "ega::device::remote_dt7::Dt7"
			constructor = member + "(" + configName + "::port, " + configName + "::watchdog_timeout_ms)"
		case "vt13":
			className = "ega::device::remote_vt13::Vt13"
			constructor = member + "(" + configName + "::port, " + configName + "::watchdog_timeout_ms)"
		case "dji_motor_group":
			className = "ega::device::dji_motor::Group"
			constructor = member + "(" + configName + "::make_config())"
		case "dm_motor":
			className = "ega::device::dm_motor::Motor"
			direction := "ega::device::dm_motor::Direction::normal"
			if truthy(mustGet(device, "reversed")) {
				direction = "ega::device::dm_motor::Direction::reversed"
			}
			constructor = member + "(" + configName + "::port, " + configName + "::tx_id, " + configName +
				"::rx_id, " + configName + "::parameters, " + direction + ", " + configName + "::watchdog_timeout_ms, " +
				configName + "::offline_tolerant)"
		case "board_comm_can":
			className = "ega::device::board_comm::Can"
			constructor = member + "(" + configName + "::make_config())"
		case "board_comm_uart":
			className = "ega::device::board_comm::Uart"
			constructor = member + "(" + configName + "::make_config())"
		case "usb":
			className = "ega::device::usb::Link"
			constructor = member + "(" + configName + "::watchdog_timeout_ms)"
		case "referee":
			className = "ega::device::referee::Referee"
			constructor = member + "(" + configName + "::port, " + configName + "::watchdog_timeout_ms)"
		case "bmi088":
			className = "ega::device::imu::Bmi088"
			constructor = member + "(" + configName + "::make_config())"
		case "custom":
			// 自定义设备的类在 app/custom/<实例名>.hpp 里，由用户自己实现协议与命令。
			className = "ega::app::custom::" + pascalCase(identifier)
			if _, isCanPort := CanPorts[getString(device, "port")]; isCanPort {
				constructor = member + "(" + configName + "::port, " + configName + "::tx_id, " + configName +
					"::rx_id, " + configName + "::watchdog_timeout_ms, " + configName + "::offline_tolerant)"
			} else {
				constructor = member + "(" + configName + "::port, " + configName + "::watchdog_timeout_ms, " +
					configName + "::offline_tolerant)"
			}
		default:
			continue
		}

		fragments.members = append(fragments.members,
			"    "+className+" "+member+";",
			"    bool "+identifier+"_updated_{false};")
		fragments.constructors = append(fragments.constructors, constructor)
		fragments.init = append(fragments.init, "    "+member+".init();")
		fragments.update = append(fragments.update, "    "+identifier+"_updated_ = "+member+".update();")
		fragments.tick = append(fragments.tick, "    "+member+".tick();")
	}
	return fragments
}

func appendMacro(target *lines, name string, body []string, parameter string) {
	macro := "#define EGA_ROBOT_" + name
	if parameter != "" {
		macro += "(" + parameter + ")"
	}
	target.push(macro + " \\")
	if len(body) == 0 {
		target.push("    (void)0")
	}
	for index, line := range body {
		if index < len(body)-1 {
			target.push(line + " \\")
		} else {
			target.push(line)
		}
	}
	target.push("")
}

func RenderCanConfig(config *Config) string {
	ids := map[string][]int64{"can1": {}, "can2": {}, "can3": {}}
	for _, entry := range config.Devices().Entries() {
		device := object(entry.Value)
		if device == nil {
			continue
		}
		port := getString(device, "port")
		if _, ok := CanPorts[port]; port == "" || !ok {
			continue
		}
		values := make([]any, 0, 4)
		if sequence, isSequence := mustGet(device, "rx_ids").([]any); isSequence {
			values = sequence
		} else if device.Has("rx_id") {
			values = []any{mustGet(device, "rx_id")}
		}
		for _, raw := range values {
			if value, ok := asInt(raw); ok && value != 0 {
				ids[port] = append(ids[port], value)
			}
		}
	}

	tag := "ega"
	if config.IsBench() {
		tag = "bench"
	}
	// 竞赛与 Bench 各自在自己的生成目录下提供同名的 can_config.hpp，
	// 命名空间保持一致，由 include 路径决定编译哪一份。
	namespace := "can_config"
	guard := "EGA_GENERATED_CAN_CONFIG_" + strings.ToUpper(tag) + "_HPP"

	output := &lines{}
	output.push(
		"// Generated by `ega config generate`; do not edit manually.",
		"#ifndef "+guard,
		"#define "+guard,
		"",
		"#include <array>",
		"#include <cstddef>",
		"#include <cstdint>",
		"",
		"namespace ega::generated::"+namespace+" {",
		fmt.Sprintf("inline constexpr std::size_t filter_capacity = %dU;", CanFilterCapacity),
	)
	for _, port := range []string{"can1", "can2", "can3"} {
		values := append([]int64{}, ids[port]...)
		for len(values) < CanFilterCapacity {
			values = append(values, 0)
		}
		values = values[:CanFilterCapacity]
		formatted := make([]string, 0, len(values))
		for _, value := range values {
			formatted = append(formatted, "0x"+strconv.FormatInt(value, 16)+"U")
		}
		output.pushf("inline constexpr std::array<std::uint32_t, filter_capacity> %s_rx_ids{{%s}};",
			port, strings.Join(formatted, ", "))
	}
	output.push("", "} // namespace ega::generated::"+namespace, "", "#endif", "")
	return output.String()
}

type protocolType struct {
	cpp  string
	size int64
}

var protocolTypes = map[string]protocolType{
	"bool": {cpp: "bool", size: 1}, "int8": {cpp: "std::int8_t", size: 1},
	"uint8": {cpp: "std::uint8_t", size: 1}, "int16": {cpp: "std::int16_t", size: 2},
	"uint16": {cpp: "std::uint16_t", size: 2}, "int32": {cpp: "std::int32_t", size: 4},
	"uint32": {cpp: "std::uint32_t", size: 4}, "float32": {cpp: "float", size: 4},
}

type protocolField struct {
	name  string
	cpp   string
	size  int64
	count int64
}

func protocolFields(device *Map, direction string) []protocolField {
	protocol := object(mustGet(device, "protocol"))
	schema := object(mustGet(protocol, direction))
	fields, isSequence := mustGet(schema, "fields").([]any)
	if !isSequence {
		return nil
	}
	result := make([]protocolField, 0, len(fields))
	for _, raw := range fields {
		field := object(raw)
		typeName := getString(field, "type")
		fieldType, known := protocolTypes[typeName]
		name, hasName := asString(mustGet(field, "name"))
		if !hasName || !known {
			continue
		}
		count := int64(1)
		if parsed, ok := asInt(mustGet(field, "count")); ok {
			count = parsed
		}
		result = append(result, protocolField{name: name, cpp: fieldType.cpp, size: fieldType.size, count: count})
	}
	return result
}

func payloadSizeOf(fields []protocolField) int64 {
	total := int64(0)
	for _, field := range fields {
		total += field.size * field.count
	}
	return total
}

func renderProtocolStruct(target *lines, name string, fields []protocolField) {
	target.push("struct " + name + " {")
	for _, field := range fields {
		fieldType := field.cpp
		if field.count != 1 {
			fieldType = "std::array<" + field.cpp + ", " + itod(field.count) + "U>"
		}
		target.push("    " + fieldType + " " + field.name + "{};")
	}
	target.push("};", "")
}

func renderProtocolCodec(target *lines, direction string, fields []protocolField) {
	structName := "Tx"
	if direction == "rx" {
		structName = "Rx"
	}
	payloadSize := payloadSizeOf(fields)
	target.push(
		"inline constexpr std::size_t "+direction+"_payload_size = "+itod(payloadSize)+"U;",
		"inline bool encode_"+direction+"(const "+structName+"& value, std::span<std::uint8_t> output)",
		"{",
		"    if (output.size() < "+direction+"_payload_size) return false;",
		"    ega::device::protocol::Writer writer(output.first("+direction+"_payload_size));",
	)
	for _, field := range fields {
		if field.count == 1 {
			target.push("    if (!writer.write(value." + field.name + ")) return false;")
		} else {
			target.push("    for (const auto item : value."+field.name+")", "    {",
				"        if (!writer.write(item)) return false;", "    }")
		}
	}
	target.push("    return writer.complete();", "}", "")
	target.push(
		"inline bool decode_"+direction+"(std::span<const std::uint8_t> input, "+structName+"& value)",
		"{",
		"    if (input.size() != "+direction+"_payload_size) return false;",
		"    ega::device::protocol::Reader reader(input);",
	)
	for _, field := range fields {
		if field.count == 1 {
			target.push("    if (!reader.read(value." + field.name + ")) return false;")
		} else {
			target.push("    for (auto& item : value."+field.name+")", "    {",
				"        if (!reader.read(item)) return false;", "    }")
		}
	}
	target.push("    return reader.complete();", "}", "")
}

func transportClass(deviceType string) string {
	switch deviceType {
	case "usb":
		return "ega::device::usb::Link"
	case "board_comm_can":
		return "ega::device::board_comm::Can"
	default:
		return "ega::device::board_comm::Uart"
	}
}

func renderTypedTransportHelpers(target *lines, deviceType, direction string) {
	classType := transportClass(deviceType)
	if direction == "tx" {
		target.push(
			"inline bool send_tx("+classType+"& link, const Tx& value)",
			"{",
			"    std::array<std::uint8_t, tx_payload_size> payload{};",
			"    if (!encode_tx(value, payload)) return false;",
			"    return link.send(std::span<const std::uint8_t>(payload.data(), payload.size()));",
			"}",
			"",
		)
		return
	}
	target.push(
		"inline bool receive_rx(const "+classType+"& link, Rx& value)",
		"{",
		"    return decode_rx(link.payload(), value);",
		"}",
		"",
	)
}

func RenderDeviceProtocol(config *Config) string {
	tag := "robot"
	if config.IsBench() {
		tag = "bench"
	}
	guard := "EGA_GENERATED_DEVICE_PROTOCOL_" + strings.ToUpper(tag) + "_HPP"

	output := &lines{}
	output.push(
		"// Generated by `ega config generate`; do not edit manually.",
		"#ifndef "+guard,
		"#define "+guard,
		"",
		`#include "device/board_comm.hpp"`,
		`#include "device/protocol_payload.hpp"`,
		`#include "device/usb_link.hpp"`,
		"#include <array>",
		"#include <cstddef>",
		"#include <cstdint>",
		"#include <span>",
		"",
		"namespace ega::generated::device_protocol {",
	)
	for _, entry := range config.Devices().Entries() {
		device := object(entry.Value)
		if device == nil {
			continue
		}
		deviceType := getString(device, "type")
		if _, ok := protocolDeviceTypes[deviceType]; !ok || object(mustGet(device, "protocol")) == nil {
			continue
		}
		identifier := cppIdentifier(entry.Key)
		txFields := protocolFields(device, "tx")
		rxFields := protocolFields(device, "rx")
		output.push("namespace " + identifier + " {")
		renderProtocolStruct(output, "Tx", txFields)
		renderProtocolStruct(output, "Rx", rxFields)
		renderProtocolCodec(output, "tx", txFields)
		renderProtocolCodec(output, "rx", rxFields)
		renderTypedTransportHelpers(output, deviceType, "tx")
		renderTypedTransportHelpers(output, deviceType, "rx")
		output.push("} // namespace "+identifier, "")
	}
	output.push("} // namespace ega::generated::device_protocol", "", "#endif", "")
	return output.String()
}

var protocolDeviceTypes = map[string]struct{}{
	"board_comm_can": {}, "board_comm_uart": {}, "usb": {},
}

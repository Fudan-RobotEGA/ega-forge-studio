package config

import (
	"math"
	"strconv"
	"strings"
)

var canDeviceTypes = map[string]struct{}{
	"dji_motor_group": {}, "dm_motor": {}, "board_comm_can": {},
}

var uartDeviceTypes = map[string]struct{}{
	"fsi6x": {}, "dt7": {}, "vt13": {}, "board_comm_uart": {}, "referee": {},
}

// customDeviceFields 是自定义设备允许的配置字段。协议、字段与命令都在
// app/custom/<实例名>.hpp 的用户代码里，配置只负责实例接线与安全策略。
var customDeviceFields = []string{"type", "port", "tx_id", "rx_id", "safety"}

func checkDeviceProtocol(errors *[]Error, name string, device *Map) {
	protocol := object(mustGet(device, "protocol"))
	label := "devices." + name + ".protocol"
	if protocol == nil {
		add(errors, label, "必须配置 tx 和 rx 协议字段")
		return
	}
	checkFields(errors, protocol, label, "tx", "rx")

	deviceType, _ := asString(mustGet(device, "type"))
	payloadLimit := int64(64)
	switch deviceType {
	case "board_comm_can":
		payloadLimit = 8
	case "board_comm_uart":
		payloadLimit = 250
	}

	for _, direction := range []string{"tx", "rx"} {
		directionLabel := label + "." + direction
		schema := object(mustGet(protocol, direction))
		if schema == nil {
			add(errors, directionLabel, "必须是对象")
			continue
		}
		checkFields(errors, schema, directionLabel, "fields")
		fields, isSequence := mustGet(schema, "fields").([]any)
		if !isSequence {
			add(errors, directionLabel+".fields", "必须是字段数组")
			continue
		}
		if len(fields) > 64 {
			add(errors, directionLabel+".fields", "最多支持 64 个字段")
		}

		names := map[string]struct{}{}
		payloadSize := int64(0)
		for index, raw := range fields {
			fieldLabel := directionLabel + ".fields[" + itod(int64(index)) + "]"
			field := object(raw)
			if field == nil {
				add(errors, fieldLabel, "必须是对象")
				continue
			}
			checkFields(errors, field, fieldLabel, "name", "type", "count", "units", "description")

			fieldName, hasName := asString(mustGet(field, "name"))
			switch {
			case !hasName || !isMemberName(fieldName):
				add(errors, fieldLabel+".name", "必须是可用的 C++ 成员名")
			case fieldName != "" && hasKey(names, fieldName):
				add(errors, fieldLabel+".name", "字段名不能重复")
			default:
				names[fieldName] = struct{}{}
			}

			typeName, _ := asString(mustGet(field, "type"))
			if fieldSize, ok := protocolFieldSizes[typeName]; ok {
				count := int64(1)
				if field.Has("count") {
					if parsed, isInt := asInt(mustGet(field, "count")); isInt {
						count = parsed
					} else {
						count = 0
					}
				}
				if count < 1 || count > 64 {
					add(errors, fieldLabel+".count", "必须是 1 到 64 之间的整数")
				} else {
					payloadSize += fieldSize * count
				}
			} else {
				add(errors, fieldLabel+".type", "类型无效，可选: "+strings.Join(protocolFieldTypeOrder, ", "))
			}

			for _, key := range []string{"units", "description"} {
				if field.Has(key) {
					if _, ok := asString(mustGet(field, key)); !ok {
						add(errors, fieldLabel+"."+key, "必须是字符串")
					}
				}
			}
		}

		if deviceType == "board_comm_can" && payloadSize == 0 {
			add(errors, directionLabel+".fields", "CAN 协议载荷不能为空")
		}
		if payloadSize > payloadLimit {
			add(errors, directionLabel+".fields", "编码后为 "+itod(payloadSize)+" 字节，超过 "+deviceType+" 上限 "+itod(payloadLimit)+" 字节")
		}
	}
}

func hasKey(values map[string]struct{}, key string) bool {
	_, ok := values[key]
	return ok
}

func checkVariables(errors *[]Error, raw any, present bool) {
	variables := object(raw)
	if present && variables == nil {
		add(errors, "variables", "必须是对象")
		return
	}
	if variables == nil {
		return
	}

	seenIDs := map[int64]string{}
	if variables.Len() > 32 {
		add(errors, "variables", "最多支持 32 个变量")
	}
	for _, name := range variables.Keys() {
		label := "variables." + name
		variable := object(mustGet(variables, name))
		if variable == nil {
			add(errors, label, "必须是对象")
			continue
		}
		checkFields(errors, variable, label, "id", "type", "access", "description", "min", "max", "units")
		if !isMemberName(name) {
			add(errors, label, "变量名必须是可用的 C++ 成员名")
		}

		if id, ok := asInt(mustGet(variable, "id")); !ok || id < 1 || id > 0xff {
			add(errors, label+".id", "必须是 0x01 到 0xff 的整数")
		} else if previous, exists := seenIDs[id]; exists {
			add(errors, label+".id", "与 "+previous+" 重复")
		} else {
			seenIDs[id] = label
		}

		typeName, _ := asString(mustGet(variable, "type"))
		variableType, hasType := variableTypes[typeName]
		if !hasType {
			add(errors, label+".type", "类型无效，可选: "+strings.Join(variableTypeOrder, ", "))
		}
		if variable.Has("access") {
			access, _ := asString(mustGet(variable, "access"))
			if access != "read_only" && access != "read_write" {
				add(errors, label+".access", "必须是 read_only 或 read_write")
			}
		}
		for _, field := range []string{"description", "units"} {
			if variable.Has(field) {
				if _, ok := asString(mustGet(variable, field)); !ok {
					add(errors, label+"."+field, "必须是字符串")
				}
			}
		}

		hasMin := variable.Has("min")
		hasMax := variable.Has("max")
		if hasMin != hasMax {
			add(errors, label, "min 和 max 必须同时配置")
		}
		if (hasMin || hasMax) && typeName == "bool" {
			add(errors, label, "bool 不支持 min/max")
		}
		if hasMin && hasMax && hasType {
			minimum, minimumOK := asNumber(mustGet(variable, "min"))
			maximum, maximumOK := asNumber(mustGet(variable, "max"))
			if !minimumOK || !maximumOK {
				add(errors, label, "min 和 max 必须是有限数值")
				continue
			}
			if variableType.integer {
				_, minIsInt := asInt(mustGet(variable, "min"))
				_, maxIsInt := asInt(mustGet(variable, "max"))
				if !minIsInt || !maxIsInt {
					add(errors, label, typeName+" 的 min 和 max 必须是整数")
				}
			}
			if minimum < variableType.minimum || maximum > variableType.maximum || minimum > maximum {
				add(errors, label, typeName+" 的范围无效或超出类型边界")
			}
		}
	}
}

func checkDevice(errors *[]Error, name string, device *Map, usedIDs map[string]string) {
	label := "devices." + name
	rawType, hasType := device.Get("type")
	deviceType, _ := asString(rawType)
	allowed := []string{
		"type", "port", "tx_id", "rx_id", "rx_ids", "model", "safety",
		"reversed", "reduction_ratio", "protocol"}
	if deviceType == "bmi088" {
		allowed = []string{"type", "mount", "vqf"}
	}
	if deviceType == "custom" {
		allowed = customDeviceFields
	}
	checkFields(errors, device, label, allowed...)

	rawPort, hasPort := device.Get("port")
	port, _ := asString(rawPort)

	if _, known := DeviceTypes[deviceType]; !known {
		add(errors, label+".type", "未知设备类型: "+textOrUndefined(rawType, hasType))
	}
	if deviceType == "usb" {
		if hasPort {
			add(errors, label+".port", "USB 端口固定，不需要配置 port")
		}
	} else if deviceType == "bmi088" {
		if hasPort {
			add(errors, label+".port", "BMI088 使用板上 SPI，不需要配置 port")
		}
	} else if _, known := Ports[port]; !known {
		add(errors, label+".port", "未知端口: "+textOrUndefined(rawPort, hasPort))
	}

	if port != "" && deviceType != "" {
		_, isCanPort := CanPorts[port]
		_, isUartPort := UartPorts[port]
		_, needsCan := canDeviceTypes[deviceType]
		_, needsUart := uartDeviceTypes[deviceType]
		if (needsCan && !isCanPort) || (needsUart && !isUartPort) {
			add(errors, label+".port", deviceType+" 不能使用 "+port)
		}
	}

	// 自定义设备的协议由用户自己实现，有些协议（例如 EC 系列电机）控制与反馈
	// 共用一个标识符，所以只有它允许自己的 tx_id 与 rx_id 相同；跨设备仍然算冲突。
	allowSharedID := deviceType == "custom"

	register := func(id any, field string) {
		if port == "" {
			return
		}
		if _, isCanPort := CanPorts[port]; !isCanPort {
			return
		}
		value, ok := asInt(id)
		if !ok || value == 0 || value > 0x7ff {
			return
		}
		key := port + ":" + itod(value)
		previous, exists := usedIDs[key]
		if !exists {
			usedIDs[key] = label + "." + field
			return
		}
		if allowSharedID && strings.HasPrefix(previous, label+".") {
			return
		}
		add(errors, label+"."+field, "与 "+previous+" 冲突")
	}

	if device.Has("tx_id") {
		checkCanID(errors, mustGet(device, "tx_id"), label+".tx_id", false)
		register(mustGet(device, "tx_id"), "tx_id")
	}
	if device.Has("rx_id") {
		checkCanID(errors, mustGet(device, "rx_id"), label+".rx_id", false)
		register(mustGet(device, "rx_id"), "rx_id")
	}

	// 自定义设备的链路由端口决定：CAN 必须成对给出收发 ID，UART 不带 CAN ID。
	if deviceType == "custom" {
		if _, isCanPort := CanPorts[port]; isCanPort {
			if !device.Has("tx_id") || !device.Has("rx_id") {
				add(errors, label, "CAN 自定义设备必须同时配置 tx_id 和 rx_id")
			}
		} else if _, isUartPort := UartPorts[port]; isUartPort {
			if device.Has("tx_id") || device.Has("rx_id") {
				add(errors, label, "UART 自定义设备不需要 tx_id 和 rx_id")
			}
		}
	}
	if device.Has("safety") {
		safety := object(mustGet(device, "safety"))
		if safety == nil {
			add(errors, label+".safety", "必须是对象")
		} else {
			checkFields(errors, safety, label+".safety", "timeout_ms", "on_offline")
			timeout, ok := asInt(mustGet(safety, "timeout_ms"))
			if !ok || timeout < 1 || timeout > 0xffff {
				add(errors, label+".safety.timeout_ms", "必须是 1 到 65535 之间的整数")
			}
			onOffline, _ := asString(mustGet(safety, "on_offline"))
			switch onOffline {
			case "ignore", "disable_all":
			case "stop":
				if deviceType != "dji_motor_group" && deviceType != "dm_motor" && deviceType != "custom" {
					add(errors, label+".safety.on_offline", "只有电机设备和自定义设备支持 stop")
				}
			default:
				add(errors, label+".safety.on_offline", "必须是 ignore、stop 或 disable_all")
			}
		}
	}

	if deviceType == "dji_motor_group" {
		ids, isSequence := mustGet(device, "rx_ids").([]any)
		if !isSequence || len(ids) == 0 || len(ids) > 4 {
			add(errors, label+".rx_ids", "必须是 1 到 4 个元素的数组")
		} else {
			if tx, ok := asInt(mustGet(device, "tx_id")); ok {
				model, _ := asString(mustGet(device, "model"))
				checkDjiFrame(errors, label, tx, model, ids)
			}
			seen := map[int64]struct{}{}
			for index, raw := range ids {
				fieldLabel := label + ".rx_ids[" + itod(int64(index)) + "]"
				id, ok := asInt(raw)
				if !ok || id < 0 || id > 0x7ff {
					add(errors, fieldLabel, "必须是有效 CAN ID")
				}
				if id != 0 {
					if _, exists := seen[id]; exists {
						add(errors, fieldLabel, "不能重复")
					}
					seen[id] = struct{}{}
				}
				register(raw, "rx_ids["+itod(int64(index))+"]")
			}
			if device.Has("reversed") {
				reversed, isSequence := mustGet(device, "reversed").([]any)
				if !isSequence || len(reversed) != len(ids) {
					add(errors, label+".reversed", "长度必须与 rx_ids 一致")
				} else {
					for index, raw := range reversed {
						if _, ok := raw.(bool); !ok {
							add(errors, label+".reversed["+itod(int64(index))+"]", "必须是布尔值")
						}
					}
				}
			}
			if device.Has("reduction_ratio") {
				ratios, isSequence := mustGet(device, "reduction_ratio").([]any)
				if !isSequence || len(ratios) != len(ids) {
					add(errors, label+".reduction_ratio", "长度必须与 rx_ids 一致")
				} else {
					for index, raw := range ratios {
						ratio, ok := asNumber(raw)
						if !ok || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
							add(errors, label+".reduction_ratio["+itod(int64(index))+"]", "必须是数字")
						} else if ratio < 0 {
							add(errors, label+".reduction_ratio["+itod(int64(index))+"]", "不能为负数，零表示采用型号默认减速比")
						}
					}
				}
			}
		}
		if model, _ := asString(mustGet(device, "model")); model == "gm6020_current" {
			add(errors, label+".model", "gm6020_current 已删除，请改用 gm6020 并由 tx_id 选择电压帧或电流帧")
		} else if !hasKey(DjiModels, model) {
			rawModel, hasModel := device.Get("model")
			add(errors, label+".model", "未知 DJI 型号: "+textOrUndefined(rawModel, hasModel))
		}
	}
	if deviceType == "dm_motor" {
		if model, _ := asString(mustGet(device, "model")); !hasKey(DmModels, model) {
			rawModel, hasModel := device.Get("model")
			add(errors, label+".model", "未知 DM 型号: "+textOrUndefined(rawModel, hasModel))
		}
		if device.Has("reversed") {
			if _, ok := mustGet(device, "reversed").(bool); !ok {
				add(errors, label+".reversed", "必须是布尔值")
			}
		}
	}
	if (deviceType == "dm_motor" || deviceType == "board_comm_can") &&
		(!device.Has("tx_id") || !device.Has("rx_id")) {
		add(errors, label, "必须同时配置 tx_id 和 rx_id")
	}
	if deviceType == "bmi088" {
		checkImuDevice(errors, label, device)
	}
	if _, ok := canOrUartProtocolDevice(deviceType); ok {
		checkDeviceProtocol(errors, name, device)
	} else if device.Has("protocol") {
		add(errors, label+".protocol", "该设备类型不支持自定义载荷协议")
	}
}

// checkDjiFrame 校验控制帧与型号、反馈槽位的对应关系。控制帧里的槽位顺序
// 就是物理帧的字节顺序，写错位置会把命令发给别的电机。
func checkDjiFrame(errors *[]Error, label string, tx int64, model string, ids []any) {
	frame, known := DjiCommandFrames[tx]
	if !known {
		add(errors, label+".tx_id", "不是 DJI 电机控制帧，无法下发命令")
		return
	}
	if frames, accepted := DjiModelFrames[model]; accepted {
		allowed := false
		for _, candidate := range frames {
			if candidate == tx {
				allowed = true
				break
			}
		}
		if !allowed {
			text := make([]string, 0, len(frames))
			for _, candidate := range frames {
				text = append(text, canIDText(candidate))
			}
			add(errors, label+".tx_id",
				"型号 "+model+" 不支持控制帧 "+canIDText(tx)+"，可用 "+strings.Join(text, "、"))
			return
		}
	}
	for index, raw := range ids {
		id, ok := asInt(raw)
		if !ok || id == 0 {
			continue
		}
		if int64(index) >= frame.Slots {
			add(errors, label+".rx_ids["+itod(int64(index))+"]",
				canIDText(tx)+" 只有 "+itod(frame.Slots)+" 个槽位，该位置只能写 0")
			continue
		}
		if expected := frame.Base + int64(index); id != expected {
			add(errors, label+".rx_ids["+itod(int64(index))+"]",
				"槽位 "+itod(int64(index))+" 只能对应反馈 ID "+canIDText(expected)+"，或写 0 禁用")
		}
	}
}

// canIDText 把 CAN ID 格式化成配置里使用的十六进制写法。
func canIDText(id int64) string {
	return "0x" + strconv.FormatInt(id, 16)
}

// checkImuDevice 校验板上 BMI088 的安装方向与滤波器参数。
func checkImuDevice(errors *[]Error, label string, device *Map) {
	mount := object(mustGet(device, "mount"))
	if device.Has("mount") && mount == nil {
		add(errors, label+".mount", "必须是对象")
	}
	if mount != nil {
		checkFields(errors, mount, label+".mount", "x_axis", "z_axis")
		if mount.Has("x_axis") {
			axis, _ := asString(mustGet(mount, "x_axis"))
			if axis != "forward" && axis != "left" && axis != "backward" && axis != "right" {
				add(errors, label+".mount.x_axis", "必须是 forward、left、backward 或 right")
			}
		}
		if mount.Has("z_axis") {
			axis, _ := asString(mustGet(mount, "z_axis"))
			if axis != "up" && axis != "down" {
				add(errors, label+".mount.z_axis", "必须是 up 或 down")
			}
		}
	}

	vqf := object(mustGet(device, "vqf"))
	if device.Has("vqf") && vqf == nil {
		add(errors, label+".vqf", "必须是对象")
	}
	if vqf != nil {
		checkFields(errors, vqf, label+".vqf", "sample_period")
		if vqf.Has("sample_period") {
			period, ok := asNumber(mustGet(vqf, "sample_period"))
			if !ok || !(period > 0) || period != period {
				add(errors, label+".vqf.sample_period", "必须是大于 0 的有限数值")
			}
		}
	}
}

func canOrUartProtocolDevice(deviceType string) (struct{}, bool) {
	switch deviceType {
	case "board_comm_can", "board_comm_uart", "usb":
		return struct{}{}, true
	default:
		return struct{}{}, false
	}
}

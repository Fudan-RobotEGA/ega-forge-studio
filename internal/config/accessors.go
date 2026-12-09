package config

// VariableEntry 是配置里声明的一个 VarTable 变量。
type VariableEntry struct {
	Name           string
	ID             int64
	Type           string
	Access         string
	Description    string
	HasDescription bool
	Units          string
	HasUnits       bool
	Min            any
	HasMin         bool
	Max            any
	HasMax         bool
}

// Host 返回 host 配置。
func (c *Config) Host() *Map {
	if c == nil {
		return nil
	}
	return object(mustGet(c.Values, "host"))
}

// VariableEntries 按文档顺序返回全部变量；缺 id 的条目会被跳过。
func (c *Config) VariableEntries() []VariableEntry {
	variables := object(mustGet(c.Values, "variables"))
	entries := make([]VariableEntry, 0, variables.Len())
	for _, item := range variables.Entries() {
		variable := object(item.Value)
		id, ok := asInt(mustGet(variable, "id"))
		if !ok {
			continue
		}
		entry := VariableEntry{Name: item.Key, ID: id, Type: "float32", Access: "read_write"}
		if value, ok := asString(mustGet(variable, "type")); ok {
			entry.Type = value
		}
		if value, ok := asString(mustGet(variable, "access")); ok {
			entry.Access = value
		}
		if value, ok := asString(mustGet(variable, "description")); ok {
			entry.Description, entry.HasDescription = value, true
		}
		if value, ok := asString(mustGet(variable, "units")); ok {
			entry.Units, entry.HasUnits = value, true
		}
		entry.Min, entry.HasMin = mustGet(variable, "min"), variable.Has("min")
		entry.Max, entry.HasMax = mustGet(variable, "max"), variable.Has("max")
		entries = append(entries, entry)
	}
	return entries
}

// VariableByID 按 ID 查找变量。
func (c *Config) VariableByID(id int64) (VariableEntry, bool) {
	for _, entry := range c.VariableEntries() {
		if entry.ID == id {
			return entry, true
		}
	}
	return VariableEntry{}, false
}

// DebugMessageID 读取 debug.messages.<name>。
func (c *Config) DebugMessageID(name string) (uint8, error) {
	debug := c.Debug()
	messages := object(mustGet(debug, "messages"))
	id, ok := asInt(mustGet(messages, name))
	if !ok || id < 0 || id > 0xff {
		return 0, &ConfigError{Message: "Debug 消息 ID 未配置或无效: debug.messages." + name}
	}
	return uint8(id), nil
}

// TelemetryField 是 debug.telemetry_fields 的一项。
type TelemetryField struct {
	Name     string
	TypeName string
	Units    string
	HasUnits bool
}

// TelemetryFields 按文档顺序返回遥测字段声明。
func (c *Config) TelemetryFields() []TelemetryField {
	debug := c.Debug()
	configured := object(mustGet(debug, "telemetry_fields"))
	fields := make([]TelemetryField, 0, configured.Len())
	for _, item := range configured.Entries() {
		field := object(item.Value)
		entry := TelemetryField{Name: item.Key, TypeName: getString(field, "type")}
		if units, ok := asString(mustGet(field, "units")); ok {
			entry.Units, entry.HasUnits = units, true
		}
		fields = append(fields, entry)
	}
	return fields
}

// LogLevelNames 是日志消息 ID 到等级名的映射来源。
var LogLevelNames = []string{"log_debug", "log_info", "log_warn", "log_error"}

// DaqConfig 是 config/targets 中 daq 段的解析结果。
//
// 该段描述 Bench 采集链路：Port 是物理端口，BlockBytes 是单帧样本载荷上限，
// SchemaID 是样本格式编号，DefaultRate 与 MaxRate 是采样率（Hz）。
type DaqConfig struct {
	Port        string
	BlockBytes  int64
	DefaultRate int64
	MaxRate     int64
}

// Daq 返回 daq 段；目标未配置该段时 ok 为 false。
func (c *Config) Daq() (DaqConfig, bool) {
	if c == nil {
		return DaqConfig{}, false
	}
	daq := object(mustGet(c.Values, "daq"))
	if daq == nil {
		return DaqConfig{}, false
	}
	result := DaqConfig{Port: getString(daq, "port")}
	result.BlockBytes, _ = asInt(mustGet(daq, "block_bytes"))
	result.DefaultRate, _ = asInt(mustGet(daq, "default_rate_hz"))
	result.MaxRate, _ = asInt(mustGet(daq, "max_rate_hz"))
	return result, true
}

// DebugMessageEntry 是 debug.messages 中的一项。
type DebugMessageEntry struct {
	Name string
	ID   int64
}

// DebugMessages 按文档顺序返回 debug.messages。
func (c *Config) DebugMessages() []DebugMessageEntry {
	debug := c.Debug()
	messages := object(mustGet(debug, "messages"))
	entries := make([]DebugMessageEntry, 0, messages.Len())
	for _, item := range messages.Entries() {
		id, ok := asInt(item.Value)
		if !ok {
			continue
		}
		entries = append(entries, DebugMessageEntry{Name: item.Key, ID: id})
	}
	return entries
}

// DebugEnabledFlags 返回 debug 的四个开关。
func (c *Config) DebugEnabledFlags() map[string]bool {
	debug := c.Debug()
	return map[string]bool{
		"enabled":   truthy(mustGet(debug, "enabled")),
		"log":       truthy(mustGet(debug, "log")),
		"telemetry": truthy(mustGet(debug, "telemetry")),
		"vartable":  truthy(mustGet(debug, "vartable")),
	}
}

// DebugPort 返回 debug.port 的配置值。
func (c *Config) DebugPort() string {
	return getString(c.Debug(), "port")
}

// getString 读取映射里的字符串字段，缺失或类型不符时返回空串。
func getString(mapping *Map, key string) string {
	text, _ := asString(mustGet(mapping, key))
	return text
}

package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// GenerateResult 是一次生成的产物路径。
type GenerateResult struct {
	Files      []string
	Scaffolded []string
	// Removed 是被清理的残留生成文件：配置不再要求它们存在了。
	Removed []string
}

// GeneratedFileStatus 是单个生成文件与磁盘内容的一致状态。
type GeneratedFileStatus struct {
	Path   string
	Status string
}

// GeneratedCheckResult 是一个目标的生成一致性结果。
type GeneratedCheckResult struct {
	Target string
	Valid  bool
	Files  []GeneratedFileStatus
}

func validationError(problems []Error) error {
	var builder strings.Builder
	builder.WriteString("配置校验失败:")
	for _, problem := range problems {
		builder.WriteString("\n- ")
		builder.WriteString(problem.Path)
		builder.WriteString(": ")
		builder.WriteString(problem.Message)
	}
	return &ConfigError{Message: builder.String()}
}

// Generate 写出该目标的全部生成文件。
func Generate(config *Config, scaffold bool) (GenerateResult, error) {
	return generate(config, scaffold, nil)
}

// GenerateWithCleanup 仅允许清理调用方已确认的文件，空列表表示不允许删除。
// 交互式保存需要先展示影响范围，生成期间新增的文件不能沿用之前的确认。
func GenerateWithCleanup(config *Config, scaffold bool, approved []string) (GenerateResult, error) {
	allowed := make(map[string]bool, len(approved))
	for _, file := range approved {
		allowed[file] = true
	}
	return generate(config, scaffold, allowed)
}

func generate(config *Config, scaffold bool, allowed map[string]bool) (GenerateResult, error) {
	if err := CheckGenerationPaths(config); err != nil {
		return GenerateResult{}, err
	}
	if problems := Validate(config); len(problems) > 0 {
		return GenerateResult{}, validationError(problems)
	}
	files := OutputFiles(config)
	paths := make([]string, 0, len(files))
	for _, file := range files {
		if err := os.MkdirAll(filepath.Dir(file.Path), 0o755); err != nil {
			return GenerateResult{}, &ConfigError{Message: "创建目录失败: " + err.Error()}
		}
		// 内容已经一致就不再写：保留原修改时间，也避免每次构建都触发重新编译。
		if existing, err := os.ReadFile(file.Path); err == nil &&
			string(existing) == file.Contents {
			paths = append(paths, file.Path)
			continue
		}
		if err := os.WriteFile(file.Path, []byte(file.Contents), 0o644); err != nil {
			return GenerateResult{}, &ConfigError{Message: "写入 " + file.Path + " 失败: " + err.Error()}
		}
		paths = append(paths, file.Path)
	}
	scaffolded := make([]string, 0, 4)
	if scaffold && !config.IsBench() {
		created, err := scaffoldProject(config)
		if err != nil {
			return GenerateResult{}, err
		}
		scaffolded = created
		fsmCreated, err := ScaffoldFsmActions(config.Root, config.FsmMachines())
		if err != nil {
			return GenerateResult{}, err
		}
		scaffolded = append(scaffolded, fsmCreated...)
	}
	removed, err := removeStaleGenerated(config, files, allowed)
	if err != nil {
		return GenerateResult{}, err
	}
	return GenerateResult{Files: paths, Scaffolded: scaffolded, Removed: removed}, nil
}

// removeStaleGenerated 删除输出目录里配置不再要求的生成文件。
//
// 生成目录是配置的投影：目录里留着上一版的头文件，它照样会进固件编译，
// 配置说不用了、固件里还在。
func removeStaleGenerated(config *Config, expected []GeneratedFile, allowed map[string]bool) ([]string, error) {
	stale, err := staleGeneratedFiles(config, expected)
	if err != nil {
		return nil, err
	}
	// 先核对整批范围，再执行任何删除。CLI 直接生成时不需要交互确认。
	if allowed != nil {
		for _, path := range stale {
			if !allowed[path] {
				return nil, &ConfigError{Message: "清理范围已变化，未删除任何文件，请重新确认：" + path}
			}
		}
	}
	for i, path := range stale {
		if err := os.Remove(path); err != nil {
			return stale[:i], &ConfigError{Message: "删除残留生成文件失败: " + path}
		}
	}
	return stale, nil
}

// StaleGeneratedFiles 预览本次生成会清理的文件，不修改磁盘。
func StaleGeneratedFiles(cfg *Config) ([]string, error) {
	expected := OutputFiles(cfg)
	// 新建或修复 Markdown 时，磁盘上尚无有效图。按编辑后的引用补齐预期头文件。
	if !cfg.IsBench() {
		for _, name := range cfg.FsmNames() {
			expected = append(expected, GeneratedFile{Path: filepath.Join(GeneratedDir(cfg), fsmHeaderName(name))})
		}
	}
	return staleGeneratedFiles(cfg, expected)
}

func staleGeneratedFiles(config *Config, expected []GeneratedFile) ([]string, error) {
	known := make(map[string]string, len(expected))
	for _, file := range expected {
		known[strings.ToLower(filepath.Base(file.Path))] = file.Path
	}
	dir := GeneratedDir(config)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if want := known[strings.ToLower(entry.Name())]; want != "" {
			if path == want {
				continue
			}
			// 大小写不敏感的文件系统会沿用磁盘原名，不能把刚写入的头文件当成残留。
			item, err := entry.Info()
			if err != nil {
				return nil, err
			}
			expectedInfo, err := os.Stat(want)
			if err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			if err == nil && os.SameFile(item, expectedInfo) {
				continue
			}
		}
		stale = append(stale, path)
	}
	return stale, nil
}

// CheckGenerated 比较生成文件与磁盘内容。
//
// 除了「该有的文件对不对」，还检查「不该有的文件是不是还在」：手改 YAML 删掉
// 引用之后，生成目录里会留下上一版的头文件，它照样会进固件编译。
func CheckGenerated(config *Config) (GeneratedCheckResult, error) {
	if err := CheckGenerationPaths(config); err != nil {
		return GeneratedCheckResult{}, err
	}
	if problems := Validate(config); len(problems) > 0 {
		return GeneratedCheckResult{}, validationError(problems)
	}
	result := GeneratedCheckResult{Target: config.Target, Valid: true}
	expected := OutputFiles(config)
	for _, file := range expected {
		status := "ok"
		actual, err := os.ReadFile(file.Path)
		if err != nil {
			status = "missing"
		} else if string(actual) != file.Contents {
			status = "different"
		}
		if status != "ok" {
			result.Valid = false
		}
		result.Files = append(result.Files, GeneratedFileStatus{Path: file.Path, Status: status})
	}
	stale, err := staleGeneratedFiles(config, expected)
	if err != nil {
		return result, err
	}
	for _, path := range stale {
		result.Valid = false
		result.Files = append(result.Files, GeneratedFileStatus{Path: path, Status: "stale"})
	}
	return result, nil
}

type overrideEntry struct {
	name      string
	file      string
	match     string
	value     any
	baseValue any
	hasBase   bool
	hasFile   bool
	hasMatch  bool
}

func overrideEntries(config *Config) []overrideEntry {
	overrides := object(mustGet(config.Values, "overrides"))
	entries := make([]overrideEntry, 0, overrides.Len())
	for _, item := range overrides.Entries() {
		value := object(item.Value)
		entry := overrideEntry{name: item.Key}
		if file, ok := asString(mustGet(value, "file")); ok {
			entry.file, entry.hasFile = file, true
		}
		if match, ok := asString(mustGet(value, "match")); ok {
			entry.match, entry.hasMatch = match, true
		}
		entry.value = mustGet(value, "value")
		entry.baseValue = mustGet(value, "base_value")
		entry.hasBase = value.Has("base_value")
		entries = append(entries, entry)
	}
	return entries
}

// replacement 复刻 TypeScript 的 replacement()：字符串原样，布尔转字面量，其余用 String()。
func replacement(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case bool:
		if typed {
			return "true"
		}
		return "false"
	default:
		return textOf(value)
	}
}

func projectFile(root, relative string) (string, bool) {
	projectRoot, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	target := filepath.Join(projectRoot, relative)
	resolved, err := filepath.Abs(target)
	if err != nil {
		return "", false
	}
	if resolved == projectRoot {
		return resolved, true
	}
	prefix := projectRoot + string(filepath.Separator)
	if strings.HasPrefix(resolved, prefix) {
		return resolved, true
	}
	return "", false
}

// CheckOverrides 校验 CubeMX 覆盖项能不能应用。
//
// 只拦结构性问题：文件不在、match 定位不到唯一一行、匹配行里找不到可改写的
// 值。这些是「文件形状变了」，工具改不动，交给人看。
//
// 值的差异不是错误：匹配行可以停在三种状态——
//
//	已应用：值就是声明值
//	待应用：值是 base_value（CubeMX 的原值）
//	其它：   值是上一版声明留下的，或者有人手改过
//
// 三种都能应用：apply 把那一行的值改成声明值。换声明值因此不需要先把文件
// 退回 base——上一版声明留下的值也能直接改掉。
//
// 值的差异由 OverrideStatuses 报告出来，闸门在人眼前，不靠工具拒绝。
func CheckOverrides(config *Config) []string {
	problems := make([]string, 0, 4)
	for _, entry := range overrideEntries(config) {
		label := "overrides." + entry.name
		if !entry.hasFile || !entry.hasMatch {
			problems = append(problems, label+": file 和 match 必须是字符串")
			continue
		}
		filePath, inside := projectFile(config.Root, entry.file)
		if !inside {
			problems = append(problems, label+": file 必须位于项目根目录内")
			continue
		}
		source, err := os.ReadFile(filePath)
		if err != nil {
			problems = append(problems, label+": 文件不存在 "+entry.file)
			continue
		}
		if !entry.hasBase {
			problems = append(problems, label+": 必须声明 base_value，"+
				"否则无从判断匹配行现在是 CubeMX 的原值还是已经被改过")
			continue
		}
		line, found := overrideMatchLine(string(source), entry)
		if !found {
			problems = append(problems, label+": match 到 "+
				itod(int64(overrideMatchCount(string(source), entry)))+" 行，必须恰好一行")
			continue
		}
		if _, index := overrideCurrentValue(line, entry); index < 0 {
			problems = append(problems, label+": 匹配行里找不到可改写的值: "+line)
		}
	}
	return problems
}

// OverrideStatus 是单个覆盖项的状态。
type OverrideStatus struct {
	Name string
	File string
	// Current 是匹配行里现在的值。
	Current string
	// Declared 是配置声明的值。
	Declared string
	// Base 是 CubeMX 生成的基准值。
	Base string
	// Applied 表示文件里已经是声明值。
	Applied bool
	// AtBase 表示文件里还是 CubeMX 的基准值。
	AtBase bool
}

// OverrideStatuses 报告每个覆盖项当前处在什么状态。
//
// 结构性问题不在这里报——那由 CheckOverrides 负责。这里只说值的情况。
func OverrideStatuses(config *Config) []OverrideStatus {
	statuses := make([]OverrideStatus, 0, 4)
	for _, entry := range overrideEntries(config) {
		status := OverrideStatus{
			Name:     entry.name,
			File:     entry.file,
			Declared: replacement(entry.value),
		}
		if entry.hasBase {
			status.Base = replacement(entry.baseValue)
		}
		filePath, inside := projectFile(config.Root, entry.file)
		if !inside {
			statuses = append(statuses, status)
			continue
		}
		source, err := os.ReadFile(filePath)
		if err == nil {
			if line, found := overrideMatchLine(string(source), entry); found {
				current, _ := overrideCurrentValue(line, entry)
				status.Current = current
				status.Applied = current == status.Declared
				status.AtBase = entry.hasBase && current == status.Base
			}
		}
		statuses = append(statuses, status)
	}
	return statuses
}

// ApplyOverrides 应用覆盖项，返回被修改的文件路径。
//
// 匹配行的值不是声明值就改成声明值，已经是声明值就是空操作：文件不动，
// 也不列进结果里。
func ApplyOverrides(config *Config) ([]string, error) {
	if problems := CheckOverrides(config); len(problems) > 0 {
		return nil, &ConfigError{Message: "覆盖项检查失败:\n- " + strings.Join(problems, "\n- ")}
	}
	changed := make([]string, 0, 4)
	for _, entry := range overrideEntries(config) {
		filePath, inside := projectFile(config.Root, entry.file)
		if !inside {
			continue
		}
		source, err := os.ReadFile(filePath)
		if err != nil {
			continue
		}
		lines := strings.Split(string(source), "\n")
		index := -1
		for lineIndex, line := range lines {
			if strings.Contains(line, entry.match) {
				index = lineIndex
				break
			}
		}
		if index < 0 {
			continue
		}
		current, offset := overrideCurrentValue(lines[index], entry)
		if offset < 0 || current == replacement(entry.value) {
			// 已经是声明值，文件不用动。
			continue
		}
		lines[index] = lines[index][:offset] + replacement(entry.value) +
			lines[index][offset+len(current):]
		if err := os.WriteFile(filePath, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
			return nil, &ConfigError{Message: "写入 " + filePath + " 失败: " + err.Error()}
		}
		changed = append(changed, filePath)
	}
	return changed, nil
}

// overrideMatchCount 数出 match 命中几行。
func overrideMatchCount(source string, entry overrideEntry) int {
	count := 0
	for _, line := range strings.Split(source, "\n") {
		if strings.Contains(line, entry.match) {
			count++
		}
	}
	return count
}

// overrideMatchLine 找出 match 命中的唯一一行。
func overrideMatchLine(source string, entry overrideEntry) (string, bool) {
	found := ""
	count := 0
	for _, line := range strings.Split(source, "\n") {
		if strings.Contains(line, entry.match) {
			found = line
			count++
		}
	}
	return found, count == 1
}

// overrideCurrentValue 报告匹配行里现在的值与它在行内的位置。
//
// 定位顺序：声明值、base_value、= 后面的数字。前两个覆盖常规情况；第三种
// 兜住「文件里是上一版声明留下的值」——那既不是 base 也不是现在的声明值，
// 但它确实是要改的那个数。
func overrideCurrentValue(line string, entry overrideEntry) (string, int) {
	if index := findOverrideValue(line, entry.value); index >= 0 {
		return replacement(entry.value), index
	}
	if entry.hasBase {
		if index := findOverrideValue(line, entry.baseValue); index >= 0 {
			return replacement(entry.baseValue), index
		}
	}
	index := strings.Index(line, "=")
	if index < 0 {
		return "", -1
	}
	rest := line[index+1:]
	trimmed := strings.TrimLeft(rest, " \t")
	offset := index + 1 + (len(rest) - len(trimmed))
	end := 0
	for end < len(trimmed) && (isDigitByte(trimmed[end]) || trimmed[end] == '-' || trimmed[end] == '+') {
		end++
	}
	if end == 0 {
		return "", -1
	}
	return trimmed[:end], offset
}

// findOverrideValue 找出匹配行里这个值的位置，按词边界匹配。
//
// 纯子串匹配会把 115200 认成 1152000 的一部分。覆盖项改的正是波特率这类
// 数字，这种误判会把「已经是别的值」当成「已应用」。
//
// 数字按数字边界找；其它类型（字符串、布尔）退回子串匹配。
func findOverrideValue(line string, value any) int {
	text := replacement(value)
	number, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return strings.Index(line, text)
	}
	digits := strconv.FormatInt(number, 10)
	for index := 0; index+len(digits) <= len(line); index++ {
		if line[index:index+len(digits)] != digits {
			continue
		}
		if index > 0 && isDigitByte(line[index-1]) {
			continue
		}
		end := index + len(digits)
		if end < len(line) && isDigitByte(line[end]) {
			continue
		}
		return index
	}
	return -1
}

// isDigitByte 判断是不是十进制数字字符。
func isDigitByte(char byte) bool {
	return char >= '0' && char <= '9'
}

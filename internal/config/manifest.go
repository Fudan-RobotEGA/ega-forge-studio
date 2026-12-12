package config

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
)

const (
	// ManifestFileName 是 EGA-Forge 项目根目录的总配置文件名。
	ManifestFileName = "egaproject.toml"

	// SupportedManifestVersion 是当前 EGA-CLI 支持的最高 manifest_version。
	SupportedManifestVersion = 1

	// ProjectTypeForge 表示 EGA-Forge 模板源仓库本身。
	ProjectTypeForge = "forge"
	// ProjectTypeRobot 表示基于 EGA-Forge 创建的具体车辆/业务项目。
	ProjectTypeRobot = "robot"

	// VariantCompetition 表示比赛固件变体（编译 app/）。
	VariantCompetition = "competition"
	// VariantBench 表示 Bench 数据采集固件变体（编译 _bench/ + bench/）。
	VariantBench = "bench"

	// DefaultUpstream 是 [forge].upstream 省略时使用的官方 EGA-Forge 仓库地址。
	DefaultUpstream = "https://github.com/Fudan-RobotEGA/EGA-Forge"
)

var semVerPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:[-+][0-9A-Za-z.-]+)?$`)

// Manifest 表示解析并校验后的 egaproject.toml 项目总配置。
type Manifest struct {
	Root            string
	Path            string
	ManifestVersion int
	Project         ProjectManifest
	Forge           ForgeManifest
	Sync            SyncManifest
	Targets         TargetsManifest
}

// ProjectManifest 描述 [project] 段中的项目基础信息。
type ProjectManifest struct {
	Name        string `toml:"name"`
	Type        string `toml:"type"`
	MCU         string `toml:"mcu"`
	Description string `toml:"description"`
}

// ForgeManifest 描述 [forge] 段中的平台版本、最低 CLI 版本与上游地址。
type ForgeManifest struct {
	Version  string `toml:"version"`
	MinCLI   string `toml:"min_cli"`
	Upstream string `toml:"upstream"`
}

// SyncManifest 描述 [sync] 段中的同步路径与排除范围。
type SyncManifest struct {
	Managed []string `toml:"managed"`
	Exclude []string `toml:"exclude"`
	Merge   []string `toml:"merge"`
}

// TargetsManifest 描述 [targets] 段中的默认目标与全部目标声明。
type TargetsManifest struct {
	Default string
	Items   map[string]TargetManifest
}

// TargetManifest 描述单个 [targets.<name>] 构建目标配置。
type TargetManifest struct {
	Name         string `toml:"-"`
	Variant      string `toml:"variant"`
	Config       string `toml:"config"`
	GeneratedDir string `toml:"generated_dir"`
	Preset       string `toml:"preset"`
	DebugPreset  string `toml:"debug_preset"`
}

type rawManifest struct {
	ManifestVersion int                       `toml:"manifest_version"`
	Project         ProjectManifest           `toml:"project"`
	Forge           ForgeManifest             `toml:"forge"`
	Sync            SyncManifest              `toml:"sync"`
	Targets         map[string]toml.Primitive `toml:"targets"`
}

// ManifestPath 返回项目根目录下 egaproject.toml 的路径。
func ManifestPath(root string) string {
	return filepath.Join(root, ManifestFileName)
}

var (
	manifestVersionLinePattern       = regexp.MustCompile(`^(\s*version\s*=\s*")([^"]*)(".*)$`)
	manifestMinCLILinePattern        = regexp.MustCompile(`^(\s*min_cli\s*=\s*")([^"]*)(".*)$`)
	manifestManagedStartRe           = regexp.MustCompile(`^(\s*)managed\s*=\s*\[`)
	manifestProjectNameRe            = regexp.MustCompile(`^(\s*name\s*=\s*)"(?:[^"\\]|\\.)*"(.*)$`)
	manifestProjectTypeRe            = regexp.MustCompile(`^(\s*type\s*=\s*)"(?:[^"\\]|\\.)*"(.*)$`)
	manifestProjectMCURe             = regexp.MustCompile(`^(\s*mcu\s*=\s*)"(?:[^"\\]|\\.)*"(.*)$`)
	manifestProjectDescriptionRe     = regexp.MustCompile(`^(\s*description\s*=\s*)"(?:[^"\\]|\\.)*"(.*)$`)
	manifestForgeUpstreamRe          = regexp.MustCompile(`^(\s*)(upstream\s*=\s*)"(?:[^"\\]|\\.)*"(.*)$`)
	manifestForgeCommentedUpstreamRe = regexp.MustCompile(`^(\s*)#\s*(upstream\s*=\s*)"(?:[^"\\]|\\.)*"(.*)$`)
)

// ManifestInitUpdate 描述 ega init 初始化或转正项目时需要原地写回 egaproject.toml 的字段。
type ManifestInitUpdate struct {
	Name         string  // 更新 [project].name（非空时生效）
	Type         string  // 更新 [project].type（非空时生效，通常为 "robot"）
	MCU          string  // 更新 [project].mcu（非空时生效）
	Description  *string // 更新 [project].description（非 nil 时生效，支持显式清空）
	ForgeVersion string  // 更新 [forge].version（非空时生效）
	Upstream     string  // 更新或写入 [forge].upstream（非空时生效）
}

// UpdateManifestForInit 原地更新 egaproject.toml 中由 ega init 设置的项目元信息，
// 保留文件原有注释、排版与换行符，并在落盘前通过 ParseManifest 做完整性校验。
func UpdateManifestForInit(root string, update ManifestInitUpdate) error {
	name := strings.TrimSpace(update.Name)
	projectType := strings.TrimSpace(update.Type)
	if projectType != "" && projectType != ProjectTypeForge && projectType != ProjectTypeRobot {
		return &ConfigError{Message: fmt.Sprintf("项目类型 %q 非法，仅支持 %q 或 %q", projectType, ProjectTypeForge, ProjectTypeRobot)}
	}
	mcu := strings.TrimSpace(update.MCU)
	upstream := strings.TrimSpace(update.Upstream)
	var normalizedVer string
	if strings.TrimSpace(update.ForgeVersion) != "" {
		normalizedVer = strings.TrimPrefix(strings.TrimSpace(update.ForgeVersion), "v")
		if _, ok := parseSemVer(normalizedVer); !ok {
			return &ConfigError{Message: fmt.Sprintf("版本号 %q 不是有效的 SemVer", update.ForgeVersion)}
		}
	}

	filePath := ManifestPath(root)
	if err := CheckConfigFile(root, ManifestFileName); err != nil {
		return err
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return &ConfigError{Message: fmt.Sprintf("读取 %s 失败: %v", filePath, err)}
	}
	lineEnding := "\n"
	if strings.Contains(string(raw), "\r\n") {
		lineEnding = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")

	section := ""
	projectSectionEnd := -1
	forgeSectionEnd := -1
	commentedUpstreamIdx := -1

	nameUpdated := name == ""
	typeUpdated := projectType == ""
	mcuUpdated := mcu == ""
	descUpdated := update.Description == nil
	verUpdated := normalizedVer == ""
	upstreamUpdated := upstream == ""

	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "[[") {
			if end := strings.Index(trimmed, "]"); end > 1 {
				section = strings.TrimSpace(trimmed[1:end])
			}
			continue
		}
		switch section {
		case "project":
			if trimmed != "" {
				projectSectionEnd = i
			}
			if !nameUpdated {
				if match := manifestProjectNameRe.FindStringSubmatch(lines[i]); match != nil {
					lines[i] = match[1] + strconv.Quote(name) + match[2]
					nameUpdated = true
					continue
				}
			}
			if !typeUpdated {
				if match := manifestProjectTypeRe.FindStringSubmatch(lines[i]); match != nil {
					lines[i] = match[1] + strconv.Quote(projectType) + match[2]
					typeUpdated = true
					continue
				}
			}
			if !mcuUpdated {
				if match := manifestProjectMCURe.FindStringSubmatch(lines[i]); match != nil {
					lines[i] = match[1] + strconv.Quote(mcu) + match[2]
					mcuUpdated = true
					continue
				}
			}
			if !descUpdated {
				if match := manifestProjectDescriptionRe.FindStringSubmatch(lines[i]); match != nil {
					lines[i] = match[1] + strconv.Quote(strings.TrimSpace(*update.Description)) + match[2]
					descUpdated = true
					continue
				}
			}
		case "forge":
			if trimmed != "" {
				forgeSectionEnd = i
			}
			if !verUpdated {
				if match := manifestVersionLinePattern.FindStringSubmatch(lines[i]); match != nil {
					lines[i] = match[1] + normalizedVer + match[3]
					verUpdated = true
					continue
				}
			}
			if !upstreamUpdated {
				if match := manifestForgeUpstreamRe.FindStringSubmatch(lines[i]); match != nil {
					lines[i] = match[1] + match[2] + strconv.Quote(upstream) + match[3]
					upstreamUpdated = true
					continue
				}
				if commentedUpstreamIdx < 0 && manifestForgeCommentedUpstreamRe.MatchString(lines[i]) {
					commentedUpstreamIdx = i
				}
			}
		}
	}

	if !nameUpdated {
		return &ConfigError{Message: fmt.Sprintf("%s 中未找到 [project].name 字段", filePath)}
	}
	if !typeUpdated {
		return &ConfigError{Message: fmt.Sprintf("%s 中未找到 [project].type 字段", filePath)}
	}
	if !verUpdated {
		return &ConfigError{Message: fmt.Sprintf("%s 中未找到 [forge].version 字段", filePath)}
	}

	// 若 [forge] 段中未找到生效的 upstream，则优先取消注释并替换已有示例行（不改变行号索引）。
	if !upstreamUpdated && commentedUpstreamIdx >= 0 {
		if match := manifestForgeCommentedUpstreamRe.FindStringSubmatch(lines[commentedUpstreamIdx]); match != nil {
			lines[commentedUpstreamIdx] = match[1] + match[2] + strconv.Quote(upstream) + match[3]
			upstreamUpdated = true
		}
	}

	// 可选字段在模板中缺失时，追加到对应 section 末尾。
	if !mcuUpdated || !descUpdated {
		if projectSectionEnd < 0 {
			return &ConfigError{Message: fmt.Sprintf("%s 中未找到 [project] 配置段", filePath)}
		}
		var additions []string
		if !mcuUpdated {
			additions = append(additions, "mcu = "+strconv.Quote(mcu))
		}
		if !descUpdated {
			additions = append(additions, "description = "+strconv.Quote(strings.TrimSpace(*update.Description)))
		}
		lines = insertLinesAfter(lines, projectSectionEnd, additions)
		if forgeSectionEnd > projectSectionEnd {
			forgeSectionEnd += len(additions)
		}
	}
	if !upstreamUpdated {
		if forgeSectionEnd < 0 {
			return &ConfigError{Message: fmt.Sprintf("%s 中未找到 [forge] 配置段", filePath)}
		}
		lines = insertLinesAfter(lines, forgeSectionEnd, []string{"upstream = " + strconv.Quote(upstream)})
	}

	next := []byte(strings.Join(lines, lineEnding))
	if _, err := ParseManifest(next, filePath); err != nil {
		return err
	}
	// 同目录写完再替换，避免转换失败时留下被截断的模板清单。
	info, err := os.Lstat(filePath)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("项目清单路径已变化：%s", filePath)
	}
	tmp, err := os.CreateTemp(root, ".egaproject-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(next); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), info.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filePath)
}

func insertLinesAfter(lines []string, index int, additions []string) []string {
	out := make([]string, 0, len(lines)+len(additions))
	out = append(out, lines[:index+1]...)
	out = append(out, additions...)
	out = append(out, lines[index+1:]...)
	return out
}

// ManifestSyncUpdate 描述 ega sync 完成后需要原地写回 egaproject.toml 的受限字段。
type ManifestSyncUpdate struct {
	Version string   // 更新 [forge].version（非空时生效）
	MinCLI  string   // 更新 [forge].min_cli（非空时生效）
	Managed []string // 替换 [sync].managed（非 nil 时生效）
}

// UpdateManifestForgeVersion 原地更新 egaproject.toml 中 [forge].version 字段，
// 保留文件原有注释、排版与换行符。
func UpdateManifestForgeVersion(root, version string) error {
	return UpdateManifestAfterSync(root, ManifestSyncUpdate{Version: version})
}

// UpdateManifestAfterSync 原地更新 egaproject.toml 中由 ega sync 维护的受限字段
// （[forge].version、可选 [forge].min_cli 与 [sync].managed），保留其余配置与注释。
func UpdateManifestAfterSync(root string, update ManifestSyncUpdate) error {
	var normalizedVer string
	if strings.TrimSpace(update.Version) != "" {
		normalizedVer = strings.TrimPrefix(strings.TrimSpace(update.Version), "v")
		if _, ok := parseSemVer(normalizedVer); !ok {
			return &ConfigError{Message: fmt.Sprintf("版本号 %q 不是有效的 SemVer", update.Version)}
		}
	}
	var normalizedMinCLI string
	if strings.TrimSpace(update.MinCLI) != "" {
		normalizedMinCLI = strings.TrimPrefix(strings.TrimSpace(update.MinCLI), "v")
		if _, ok := parseSemVer(normalizedMinCLI); !ok {
			return &ConfigError{Message: fmt.Sprintf("min_cli %q 不是有效的 SemVer", update.MinCLI)}
		}
	}

	filePath := ManifestPath(root)
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return &ConfigError{Message: fmt.Sprintf("读取 %s 失败: %v", filePath, err)}
	}
	lineEnding := "\n"
	if strings.Contains(string(raw), "\r\n") {
		lineEnding = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")

	section := ""
	versionUpdated := normalizedVer == ""
	minCLIUpdated := normalizedMinCLI == ""
	managedUpdated := update.Managed == nil

	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "[[") {
			if end := strings.Index(trimmed, "]"); end > 1 {
				section = strings.TrimSpace(trimmed[1:end])
			}
			continue
		}
		if section == "forge" {
			if !versionUpdated {
				if match := manifestVersionLinePattern.FindStringSubmatch(lines[i]); match != nil {
					lines[i] = match[1] + normalizedVer + match[3]
					versionUpdated = true
					continue
				}
			}
			if !minCLIUpdated {
				if match := manifestMinCLILinePattern.FindStringSubmatch(lines[i]); match != nil {
					lines[i] = match[1] + normalizedMinCLI + match[3]
					minCLIUpdated = true
					continue
				}
			}
		}
		if section == "sync" && !managedUpdated {
			if match := manifestManagedStartRe.FindStringSubmatch(lines[i]); match != nil {
				endIdx, ok := findTOMLArrayEnd(lines, i)
				if !ok {
					return &ConfigError{Message: fmt.Sprintf("%s 中的 [sync].managed 数组未正确闭合", filePath)}
				}
				replacement := formatManagedArrayLines(match[1], update.Managed)
				nextLines := make([]string, 0, len(lines)-(endIdx-i+1)+len(replacement))
				nextLines = append(nextLines, lines[:i]...)
				nextLines = append(nextLines, replacement...)
				nextLines = append(nextLines, lines[endIdx+1:]...)
				lines = nextLines
				i += len(replacement) - 1
				managedUpdated = true
			}
		}
	}
	if !versionUpdated {
		return &ConfigError{Message: fmt.Sprintf("%s 中未找到 [forge].version 字段", filePath)}
	}
	if !minCLIUpdated {
		return &ConfigError{Message: fmt.Sprintf("%s 中未找到 [forge].min_cli 字段", filePath)}
	}
	if !managedUpdated {
		return &ConfigError{Message: fmt.Sprintf("%s 中未找到 [sync].managed 字段", filePath)}
	}

	next := []byte(strings.Join(lines, lineEnding))
	if _, err := ParseManifest(next, filePath); err != nil {
		return err
	}
	if err := os.WriteFile(filePath, next, 0o644); err != nil {
		return &ConfigError{Message: fmt.Sprintf("写入 %s 失败: %v", filePath, err)}
	}
	return nil
}

func findTOMLArrayEnd(lines []string, startIdx int) (int, bool) {
	depth := 0
	for i := startIdx; i < len(lines); i++ {
		line := lines[i]
		inQuote := false
		escaped := false
		for j := 0; j < len(line); j++ {
			ch := line[j]
			if inQuote {
				if escaped {
					escaped = false
					continue
				}
				if ch == '\\' {
					escaped = true
				} else if ch == '"' {
					inQuote = false
				}
				continue
			}
			if ch == '#' {
				break
			}
			switch ch {
			case '"':
				inQuote = true
			case '[':
				depth++
			case ']':
				depth--
				if depth == 0 {
					return i, true
				}
			}
		}
	}
	return -1, false
}

func formatManagedArrayLines(indent string, items []string) []string {
	if len(items) == 0 {
		return []string{indent + "managed = []"}
	}
	out := make([]string, 0, len(items)+2)
	out = append(out, indent+"managed = [")
	for _, item := range items {
		out = append(out, indent+"    "+strconv.Quote(item)+",")
	}
	out = append(out, indent+"]")
	return out
}

// ReadManifestVersion 仅读取 egaproject.toml 中的 manifest_version，供跨大版本门禁判断。
func ReadManifestVersion(root string) (int, error) {
	raw, err := os.ReadFile(ManifestPath(root))
	if err != nil {
		return 0, err
	}
	var header struct {
		ManifestVersion int `toml:"manifest_version"`
	}
	if _, err := toml.Decode(string(raw), &header); err != nil {
		return 0, err
	}
	return header.ManifestVersion, nil
}

// CompareSemVerStrings 比较两个 SemVer 字符串（允许带 v 前缀）。
func CompareSemVerStrings(a, b string) (int, bool) {
	va, okA := parseSemVer(a)
	vb, okB := parseSemVer(b)
	if !okA || !okB {
		return 0, false
	}
	return compareSemVer(va, vb), true
}

// LoadManifest 读取并校验项目根目录下的 egaproject.toml。
func LoadManifest(root string) (*Manifest, error) {
	filePath := ManifestPath(root)
	source, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, &ConfigError{Message: fmt.Sprintf("未找到项目清单文件 %s，当前目录不是有效的 EGA-Forge 项目: %s", ManifestFileName, root)}
		}
		return nil, &ConfigError{Message: fmt.Sprintf("读取 %s 失败: %v", filePath, err)}
	}
	manifest, err := ParseManifest(source, filePath)
	if err != nil {
		return nil, err
	}
	manifest.Root = root
	return manifest, nil
}

// ParseManifest 解析并校验给定的 egaproject.toml 字节内容。
func ParseManifest(source []byte, filePath string) (*Manifest, error) {
	var raw rawManifest
	meta, err := toml.Decode(string(source), &raw)
	if err != nil {
		return nil, &ConfigError{Message: fmt.Sprintf("解析 %s 失败: %v", filePath, err)}
	}

	targets := TargetsManifest{
		Items: make(map[string]TargetManifest),
	}
	for key, prim := range raw.Targets {
		if key == "default" {
			var defaultName string
			if err := meta.PrimitiveDecode(prim, &defaultName); err != nil {
				return nil, &ConfigError{Message: fmt.Sprintf("%s 中 [targets].default 必须是字符串: %v", filePath, err)}
			}
			targets.Default = strings.TrimSpace(defaultName)
			continue
		}
		var item TargetManifest
		if err := meta.PrimitiveDecode(prim, &item); err != nil {
			return nil, &ConfigError{Message: fmt.Sprintf("%s 中 [targets.%s] 格式无效: %v", filePath, key, err)}
		}
		item.Name = key
		item.Variant = strings.TrimSpace(item.Variant)
		if item.Variant == "" {
			item.Variant = VariantCompetition
		}
		item.Config = strings.TrimSpace(item.Config)
		item.GeneratedDir = strings.TrimSpace(item.GeneratedDir)
		item.Preset = strings.TrimSpace(item.Preset)
		item.DebugPreset = strings.TrimSpace(item.DebugPreset)
		targets.Items[key] = item
	}

	if undecoded := meta.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, 0, len(undecoded))
		for _, k := range undecoded {
			keys = append(keys, k.String())
		}
		sort.Strings(keys)
		return nil, &ConfigError{Message: fmt.Sprintf("%s 包含未识别的字段: %s", filePath, strings.Join(keys, ", "))}
	}

	manifest := &Manifest{
		Path:            filePath,
		ManifestVersion: raw.ManifestVersion,
		Project: ProjectManifest{
			Name:        strings.TrimSpace(raw.Project.Name),
			Type:        strings.TrimSpace(raw.Project.Type),
			MCU:         strings.TrimSpace(raw.Project.MCU),
			Description: strings.TrimSpace(raw.Project.Description),
		},
		Forge: ForgeManifest{
			Version:  strings.TrimSpace(raw.Forge.Version),
			MinCLI:   strings.TrimSpace(raw.Forge.MinCLI),
			Upstream: strings.TrimSpace(raw.Forge.Upstream),
		},
		Sync: SyncManifest{
			Managed: trimSlice(raw.Sync.Managed),
			Exclude: trimSlice(raw.Sync.Exclude),
			Merge:   trimSlice(raw.Sync.Merge),
		},
		Targets: targets,
	}

	if err := ValidateManifest(manifest); err != nil {
		return nil, err
	}
	return manifest, nil
}

// ValidateManifest 校验 Manifest 的完整性与合法性，不合法时直接返回错误（Fail Fast）。
func ValidateManifest(m *Manifest) error {
	if m == nil {
		return &ConfigError{Message: "项目清单为空"}
	}
	source := m.Path
	if source == "" {
		source = ManifestFileName
	}

	if m.ManifestVersion == 0 {
		return &ConfigError{Message: fmt.Sprintf("%s 缺少 manifest_version", source)}
	}
	if m.ManifestVersion < 1 || m.ManifestVersion > SupportedManifestVersion {
		return &ConfigError{Message: fmt.Sprintf("%s 的 manifest_version=%d 不受当前 EGA-CLI 支持（支持 <= %d），请运行 ega update 升级 EGA-CLI", source, m.ManifestVersion, SupportedManifestVersion)}
	}

	if m.Project.Name == "" {
		return &ConfigError{Message: fmt.Sprintf("%s 缺少 [project].name", source)}
	}
	switch m.Project.Type {
	case ProjectTypeForge, ProjectTypeRobot:
	default:
		return &ConfigError{Message: fmt.Sprintf("%s 的 [project].type=%q 非法，仅支持 %q 或 %q", source, m.Project.Type, ProjectTypeForge, ProjectTypeRobot)}
	}

	if m.Forge.Version == "" {
		return &ConfigError{Message: fmt.Sprintf("%s 缺少 [forge].version", source)}
	}
	if _, ok := parseSemVer(m.Forge.Version); !ok {
		return &ConfigError{Message: fmt.Sprintf("%s 的 [forge].version=%q 不是有效的 SemVer 版本号（如 0.5.0）", source, m.Forge.Version)}
	}
	if m.Forge.MinCLI == "" {
		return &ConfigError{Message: fmt.Sprintf("%s 缺少 [forge].min_cli", source)}
	}
	if _, ok := parseSemVer(m.Forge.MinCLI); !ok {
		return &ConfigError{Message: fmt.Sprintf("%s 的 [forge].min_cli=%q 不是有效的 SemVer 版本号（如 0.4.0）", source, m.Forge.MinCLI)}
	}

	for field, paths := range map[string][]string{
		"[sync].managed": m.Sync.Managed,
		"[sync].exclude": m.Sync.Exclude,
		"[sync].merge":   m.Sync.Merge,
	} {
		for _, p := range paths {
			if err := validateManifestRelativePath(p); err != nil {
				return &ConfigError{Message: fmt.Sprintf("%s 的 %s 包含非法路径 %q: %v", source, field, p, err)}
			}
		}
	}

	if len(m.Targets.Items) == 0 {
		return &ConfigError{Message: fmt.Sprintf("%s 至少需要在 [targets] 中声明一个构建目标", source)}
	}
	if m.Targets.Default == "" {
		return &ConfigError{Message: fmt.Sprintf("%s 缺少 [targets].default", source)}
	}
	if _, ok := m.Targets.Items[m.Targets.Default]; !ok {
		return &ConfigError{Message: fmt.Sprintf("%s 的 [targets].default=%q 未在 [targets] 中声明", source, m.Targets.Default)}
	}

	for _, name := range m.TargetNames() {
		item := m.Targets.Items[name]
		if !targetPattern.MatchString(name) {
			return &ConfigError{Message: fmt.Sprintf("%s 的目标名称 %q 非法", source, name)}
		}
		switch item.ResolvedVariant() {
		case VariantCompetition, VariantBench:
		default:
			return &ConfigError{Message: fmt.Sprintf("%s 的 [targets.%s].variant=%q 非法，仅支持 %q 或 %q", source, name, item.Variant, VariantCompetition, VariantBench)}
		}
		if item.Config == "" {
			return &ConfigError{Message: fmt.Sprintf("%s 缺少 [targets.%s].config", source, name)}
		}
		if err := validateManifestRelativePath(item.Config); err != nil {
			return &ConfigError{Message: fmt.Sprintf("%s 的 [targets.%s].config=%q 非法: %v", source, name, item.Config, err)}
		}
		if item.GeneratedDir == "" {
			return &ConfigError{Message: fmt.Sprintf("%s 缺少 [targets.%s].generated_dir", source, name)}
		}
		if err := validateManifestRelativePath(item.GeneratedDir); err != nil {
			return &ConfigError{Message: fmt.Sprintf("%s 的 [targets.%s].generated_dir=%q 非法: %v", source, name, item.GeneratedDir, err)}
		}
		if item.Preset == "" {
			return &ConfigError{Message: fmt.Sprintf("%s 缺少 [targets.%s].preset", source, name)}
		}
	}

	return nil
}

// CheckMinCLIVersion 校验当前 EGA-CLI 版本是否满足 [forge].min_cli 要求。
// 本地源码构建的开发版本（空字符串、"dev" 或 "dev-..."）不做版本拦截。
func (m *Manifest) CheckMinCLIVersion(cliVersion string) error {
	if m == nil {
		return nil
	}
	trimmed := strings.TrimSpace(cliVersion)
	lower := strings.ToLower(trimmed)
	if trimmed == "" || lower == "dev" || strings.HasPrefix(lower, "dev-") {
		return nil
	}
	current, ok := parseSemVer(trimmed)
	if !ok {
		return nil
	}
	required, ok := parseSemVer(m.Forge.MinCLI)
	if !ok {
		return &ConfigError{Message: fmt.Sprintf("%s 的 [forge].min_cli=%q 无效", ManifestFileName, m.Forge.MinCLI)}
	}
	if compareSemVer(current, required) < 0 {
		return &ConfigError{Message: fmt.Sprintf(
			"当前 EGA-CLI 版本 %s 低于项目 %s 要求的最低版本 min_cli=%s，请运行 ega update 升级 EGA-CLI",
			trimmed, ManifestFileName, m.Forge.MinCLI,
		)}
	}
	return nil
}

// UpstreamURL 返回上游 EGA-Forge 仓库地址，未显式配置时返回官方默认地址。
func (m *Manifest) UpstreamURL() string {
	if m != nil && m.Forge.Upstream != "" {
		return m.Forge.Upstream
	}
	return DefaultUpstream
}

// Target 按名称查找已声明的构建目标；未声明时直接报错。
func (m *Manifest) Target(name string) (TargetManifest, error) {
	if m == nil {
		return TargetManifest{}, &ConfigError{Message: "项目清单未加载"}
	}
	item, ok := m.Targets.Items[name]
	if !ok {
		return TargetManifest{}, &ConfigError{Message: fmt.Sprintf(
			"目标 %q 未在 %s 中声明（可用目标: %s）",
			name, ManifestFileName, strings.Join(m.TargetNames(), ", "),
		)}
	}
	return item, nil
}

// TargetNames 按字母序返回所有已声明的目标名称，保证遍历顺序稳定。
func (m *Manifest) TargetNames() []string {
	if m == nil || len(m.Targets.Items) == 0 {
		return nil
	}
	names := make([]string, 0, len(m.Targets.Items))
	for name := range m.Targets.Items {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ResolvedVariant 返回规范化后的固件变体名称，未设置时默认返回 competition。
func (t TargetManifest) ResolvedVariant() string {
	if t.Variant == "" {
		return VariantCompetition
	}
	return t.Variant
}

type semVer struct {
	major int
	minor int
	patch int
}

func parseSemVer(text string) (semVer, bool) {
	match := semVerPattern.FindStringSubmatch(strings.TrimSpace(text))
	if match == nil {
		return semVer{}, false
	}
	major, err1 := strconv.Atoi(match[1])
	minor, err2 := strconv.Atoi(match[2])
	patch, err3 := strconv.Atoi(match[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return semVer{}, false
	}
	return semVer{major: major, minor: minor, patch: patch}, true
}

func compareSemVer(a, b semVer) int {
	if a.major != b.major {
		if a.major < b.major {
			return -1
		}
		return 1
	}
	if a.minor != b.minor {
		if a.minor < b.minor {
			return -1
		}
		return 1
	}
	if a.patch != b.patch {
		if a.patch < b.patch {
			return -1
		}
		return 1
	}
	return 0
}

func trimSlice(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, strings.TrimSpace(item))
	}
	return out
}

func validateManifestRelativePath(raw string) error {
	if raw == "" {
		return fmt.Errorf("路径不能为空")
	}
	if strings.Contains(raw, "\\") {
		return fmt.Errorf("请使用 POSIX 风格正斜杠 '/'")
	}
	if strings.HasPrefix(raw, "/") || filepath.IsAbs(raw) {
		return fmt.Errorf("必须是相对项目根目录的路径")
	}
	// 防止 Windows 盘符路径（如 C:foo）。
	if len(raw) >= 2 && raw[1] == ':' {
		return fmt.Errorf("必须是相对项目根目录的路径")
	}
	cleaned := path.Clean(strings.TrimSuffix(raw, "/"))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("不能指向项目根目录之外")
	}
	return nil
}

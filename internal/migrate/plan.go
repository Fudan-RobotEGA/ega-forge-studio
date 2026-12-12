package migrate

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"egaforge/studio/internal/config"
)

// PlannedTarget 描述迁移后写入 egaproject.toml 的单个构建目标。
type PlannedTarget struct {
	Name         string
	Variant      string
	Config       string
	GeneratedDir string
	Preset       string
	DebugPreset  string
}

// IncludeRewrite 描述业务源码中需要从 _ega/ 改写为 _egadapter/ 的一处 #include。
type IncludeRewrite struct {
	Path   string // 相对工程根的 POSIX 路径
	Line   int
	Before string
	After  string
}

// RenamePair 描述迁移时需要重命名的工程内文件。
type RenamePair struct {
	From string
	To   string
}

// Plan 描述一次完整的旧工程迁移计划（只读计算，可用于 --dry-run 预览与实际执行）。
type Plan struct {
	Root            string
	LegacyVersion   string
	TargetVersion   string
	ProjectName     string
	DefaultTarget   string
	Targets         []PlannedTarget
	ManagedPaths    []string
	RemovePaths     []string
	Renames         []RenamePair
	IncludeRewrites []IncludeRewrite
	ManifestContent string
}

var (
	// 严格锚定行首 #include 预处理指令，绝不误伤变量名、注释或命名空间。
	legacyIncludePattern = regexp.MustCompile(`(?m)^([ \t]*#[ \t]*include[ \t]*["<](?:\.\./)*)_ega/([^">\r\n]+[">])`)
	defaultManagedPaths  = []string{
		"_bench/",
		"_cmake/",
		"_egadapter/",
		"_third_party/",
		"CMakeLists.txt",
		"CMakePresets.json",
		"config/project.schema.yaml",
	}
)

// BuildPlan 扫描旧工程并结合上游目标版本目录生成迁移计划。
// upstreamRoot 可为空（仅离线估算）；提供时将读取上游的 egaproject.toml 同步规则与标准 bench 场景列表。
func BuildPlan(root, targetVersion, upstreamRoot string) (*Plan, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(config.ManifestPath(absRoot)); err == nil {
		return nil, fmt.Errorf("当前目录已存在 %s，无需迁移；如需更新框架请运行 ega sync", config.ManifestFileName)
	}
	if !IsLegacyProject(absRoot) {
		return nil, fmt.Errorf("目录 %s 不是可识别的旧版 EGA-Forge 工程（需包含 _ega/、CMakeLists.txt 与 config/targets/）", absRoot)
	}

	targets, defaultTarget, renames, err := discoverLegacyTargets(absRoot)
	if err != nil {
		return nil, err
	}

	managed := append([]string(nil), defaultManagedPaths...)
	minCLI := "0.4.0"
	mcu := "stm32h723vgt6"
	if upstreamRoot != "" {
		if upManifest, loadErr := config.LoadManifest(upstreamRoot); loadErr == nil {
			if len(upManifest.Sync.Managed) > 0 {
				managed = append([]string(nil), upManifest.Sync.Managed...)
			}
			if upManifest.Forge.MinCLI != "" {
				minCLI = upManifest.Forge.MinCLI
			}
			if upManifest.Project.MCU != "" {
				mcu = upManifest.Project.MCU
			}
		}
	}

	cleanVersion := strings.TrimPrefix(strings.TrimSpace(targetVersion), "v")
	if cleanVersion == "" {
		cleanVersion = "0.5.0"
	}

	projectName := filepath.Base(absRoot)
	if projectName == "" || projectName == "." || projectName == string(filepath.Separator) {
		projectName = "EGA-Robot"
	}

	removePaths := collectLegacyRemovals(absRoot, upstreamRoot)
	rewrites, err := scanLegacyIncludes(absRoot)
	if err != nil {
		return nil, err
	}

	plan := &Plan{
		Root:            absRoot,
		LegacyVersion:   ReadLegacyVersion(absRoot),
		TargetVersion:   cleanVersion,
		ProjectName:     projectName,
		DefaultTarget:   defaultTarget,
		Targets:         targets,
		ManagedPaths:    managed,
		RemovePaths:     removePaths,
		Renames:         renames,
		IncludeRewrites: rewrites,
	}
	plan.ManifestContent = renderManifest(plan, minCLI, mcu)
	return plan, nil
}

func discoverLegacyTargets(root string) ([]PlannedTarget, string, []RenamePair, error) {
	targetsDir := filepath.Join(root, "config", "targets")
	entries, err := os.ReadDir(targetsDir)
	if err != nil {
		return nil, "", nil, fmt.Errorf("读取 %s 失败: %w", targetsDir, err)
	}
	hasBenchFile := false
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(path.Ext(entry.Name()))
		if ext != ".yaml" && ext != ".yml" {
			continue
		}
		if strings.EqualFold(strings.TrimSuffix(entry.Name(), path.Ext(entry.Name())), "bench") {
			hasBenchFile = true
			break
		}
	}

	var targets []PlannedTarget
	var renames []RenamePair
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		origExt := path.Ext(entry.Name())
		ext := strings.ToLower(origExt)
		if ext != ".yaml" && ext != ".yml" {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), origExt)
		if name == "" {
			continue
		}
		configRel := path.Join("config/targets", entry.Name())
		// 旧版工程（0.3.x / 0.4.x）的 Bench 目标名为 test.yaml，
		// 若无同名 bench.yaml，迁移时统一重命名为 bench.yaml 以对齐新版 arm-bench 预设。
		if strings.EqualFold(name, "test") && !hasBenchFile {
			newRel := path.Join("config/targets", "bench"+origExt)
			renames = append(renames, RenamePair{From: configRel, To: newRel})
			name = "bench"
			configRel = newRel
			hasBenchFile = true
		}
		t := PlannedTarget{
			Name:         name,
			Variant:      config.VariantCompetition,
			Config:       configRel,
			GeneratedDir: "app/generated/",
			Preset:       "arm-release",
			DebugPreset:  "arm-debug",
		}
		if strings.EqualFold(name, "bench") || strings.EqualFold(name, "test") {
			t.Variant = config.VariantBench
			t.GeneratedDir = "bench/generated/"
			t.Preset = "arm-bench"
			t.DebugPreset = ""
		}
		targets = append(targets, t)
	}
	if len(targets) == 0 {
		return nil, "", nil, fmt.Errorf("config/targets/ 下未找到任何 YAML 目标配置文件")
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].Name < targets[j].Name })

	defaultTarget := targets[0].Name
	for _, t := range targets {
		if t.Name == "robot" {
			defaultTarget = t.Name
			break
		}
	}
	if defaultTarget != "robot" {
		for _, t := range targets {
			if t.Variant == config.VariantCompetition {
				defaultTarget = t.Name
				break
			}
		}
	}
	return targets, defaultTarget, renames, nil
}

func collectLegacyRemovals(root, upstreamRoot string) []string {
	var removals []string
	addIfExists := func(rel string) {
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			removals = append(removals, rel)
		}
	}
	addIfExists("_ega/")
	addIfExists("_tools/")
	addIfExists("ega.cmd")
	addIfExists("AGENT.md")
	addIfExists("VERSION")

	// config/schema/：若里面只有 project.schema.yaml，清理整个目录；否则仅删旧 schema 文件。
	schemaDir := filepath.Join(root, "config", "schema")
	if entries, err := os.ReadDir(schemaDir); err == nil {
		onlyOfficial := true
		for _, e := range entries {
			if e.Name() != "project.schema.yaml" {
				onlyOfficial = false
				break
			}
		}
		if onlyOfficial {
			removals = append(removals, "config/schema/")
		} else {
			addIfExists("config/schema/project.schema.yaml")
		}
	}

	// bench/scenarios/：仅清理上游 _bench/scenarios/ 已接管的官方标准场景，保留用户自定义场景。
	if upstreamRoot != "" {
		upScenariosDir := filepath.Join(upstreamRoot, "_bench", "scenarios")
		if upEntries, err := os.ReadDir(upScenariosDir); err == nil {
			for _, e := range upEntries {
				if e.IsDir() {
					continue
				}
				rel := path.Join("bench/scenarios", e.Name())
				addIfExists(rel)
			}
		}
	}

	sort.Strings(removals)
	return removals
}

func scanLegacyIncludes(root string) ([]IncludeRewrite, error) {
	var rewrites []IncludeRewrite
	for _, sub := range []string{"app", "bench"} {
		base := filepath.Join(root, sub)
		if !isDir(base) {
			continue
		}
		err := filepath.WalkDir(base, func(file string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				if entry.Name() == "generated" {
					return filepath.SkipDir
				}
				return nil
			}
			if !entry.Type().IsRegular() {
				return nil
			}
			switch strings.ToLower(filepath.Ext(file)) {
			case ".c", ".cc", ".cpp", ".cxx", ".h", ".hpp":
			default:
				return nil
			}
			data, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			if !bytes.Contains(data, []byte("_ega/")) {
				return nil
			}
			rel, err := filepath.Rel(root, file)
			if err != nil {
				rel = file
			}
			rel = filepath.ToSlash(rel)
			lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
			for i, line := range lines {
				if !legacyIncludePattern.MatchString(line) {
					continue
				}
				replaced := legacyIncludePattern.ReplaceAllString(line, "${1}_egadapter/${2}")
				if replaced != line {
					rewrites = append(rewrites, IncludeRewrite{
						Path:   rel,
						Line:   i + 1,
						Before: strings.TrimSpace(line),
						After:  strings.TrimSpace(replaced),
					})
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return rewrites, nil
}

func renderManifest(p *Plan, minCLI, mcu string) string {
	var b strings.Builder
	b.WriteString("# EGA-Forge 项目总配置文件（由 ega migrate 自动生成）\n")
	b.WriteString("manifest_version = 1\n\n")
	b.WriteString("[project]\n")
	fmt.Fprintf(&b, "name = %s\n", strconv.Quote(p.ProjectName))
	b.WriteString("type = \"robot\"\n")
	if mcu != "" {
		fmt.Fprintf(&b, "mcu = %s\n", strconv.Quote(mcu))
	}
	b.WriteString("\n[forge]\n")
	fmt.Fprintf(&b, "version = %s\n", strconv.Quote(p.TargetVersion))
	fmt.Fprintf(&b, "min_cli = %s\n", strconv.Quote(minCLI))
	b.WriteString("\n[sync]\n")
	b.WriteString("managed = [\n")
	for _, item := range p.ManagedPaths {
		fmt.Fprintf(&b, "    %s,\n", strconv.Quote(item))
	}
	b.WriteString("]\n")
	b.WriteString("exclude = []\n\n")
	b.WriteString("[targets]\n")
	fmt.Fprintf(&b, "default = %s\n", strconv.Quote(p.DefaultTarget))
	for _, t := range p.Targets {
		fmt.Fprintf(&b, "\n[targets.%s]\n", formatTOMLKey(t.Name))
		fmt.Fprintf(&b, "variant = %s\n", strconv.Quote(t.Variant))
		fmt.Fprintf(&b, "config = %s\n", strconv.Quote(t.Config))
		fmt.Fprintf(&b, "generated_dir = %s\n", strconv.Quote(t.GeneratedDir))
		fmt.Fprintf(&b, "preset = %s\n", strconv.Quote(t.Preset))
		if t.DebugPreset != "" {
			fmt.Fprintf(&b, "debug_preset = %s\n", strconv.Quote(t.DebugPreset))
		}
	}
	return b.String()
}

var bareTOMLKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func formatTOMLKey(name string) string {
	if bareTOMLKey.MatchString(name) {
		return name
	}
	return strconv.Quote(name)
}

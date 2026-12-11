package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const defaultFirmwareArtifactName = "EGAForge"

type cmakePresetsFile struct {
	ConfigurePresets []cmakeConfigurePreset `json:"configurePresets"`
}

type cmakeConfigurePreset struct {
	Name      string          `json:"name"`
	Hidden    bool            `json:"hidden"`
	Inherits  json.RawMessage `json:"inherits"`
	BinaryDir string          `json:"binaryDir"`
}

func (p cmakeConfigurePreset) parentNames() ([]string, error) {
	trimmed := strings.TrimSpace(string(p.Inherits))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	var single string
	if err := json.Unmarshal(p.Inherits, &single); err == nil {
		if single == "" {
			return nil, nil
		}
		return []string{single}, nil
	}
	var many []string
	if err := json.Unmarshal(p.Inherits, &many); err == nil {
		return many, nil
	}
	return nil, fmt.Errorf("preset %q 的 inherits 字段格式无效", p.Name)
}

// resolveCMakePresetBinaryDir 解析项目根目录的 CMakePresets.json（及可选
// CMakeUserPresets.json），校验目标 configure preset 存在并返回其构建目录绝对路径。
func resolveCMakePresetBinaryDir(root, presetName string) (string, error) {
	mainPath := filepath.Join(root, "CMakePresets.json")
	presets, err := loadCMakePresetsFile(mainPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("未找到 CMakePresets.json: %s", mainPath)
		}
		return "", err
	}

	byName := make(map[string]cmakeConfigurePreset, len(presets.ConfigurePresets))
	for _, preset := range presets.ConfigurePresets {
		if preset.Name != "" {
			byName[preset.Name] = preset
		}
	}

	userPath := filepath.Join(root, "CMakeUserPresets.json")
	if userPresets, userErr := loadCMakePresetsFile(userPath); userErr == nil {
		for _, preset := range userPresets.ConfigurePresets {
			if preset.Name != "" {
				byName[preset.Name] = preset
			}
		}
	} else if !errors.Is(userErr, os.ErrNotExist) {
		return "", userErr
	}

	target, exists := byName[presetName]
	if !exists || target.Hidden {
		available := make([]string, 0, len(byName))
		for name, preset := range byName {
			if !preset.Hidden {
				available = append(available, name)
			}
		}
		sort.Strings(available)
		if len(available) > 0 {
			return "", fmt.Errorf("CMakePresets.json 中未找到构建预设 %q（可用预设：%s）",
				presetName, strings.Join(available, "、"))
		}
		return "", fmt.Errorf("CMakePresets.json 中未找到构建预设 %q", presetName)
	}

	rawDir, err := resolveInheritedBinaryDir(presetName, byName, map[string]bool{})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(rawDir) == "" {
		return filepath.Join(root, "build", presetName), nil
	}
	expanded := expandCMakePresetMacros(rawDir, root, presetName)
	if filepath.IsAbs(expanded) {
		return filepath.Clean(expanded), nil
	}
	return filepath.Clean(filepath.Join(root, filepath.FromSlash(expanded))), nil
}

func loadCMakePresetsFile(path string) (cmakePresetsFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return cmakePresetsFile{}, err
	}
	var parsed cmakePresetsFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return cmakePresetsFile{}, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	return parsed, nil
}

func resolveInheritedBinaryDir(name string, byName map[string]cmakeConfigurePreset, visited map[string]bool) (string, error) {
	if visited[name] {
		return "", nil
	}
	visited[name] = true
	preset, ok := byName[name]
	if !ok {
		return "", nil
	}
	if strings.TrimSpace(preset.BinaryDir) != "" {
		return preset.BinaryDir, nil
	}
	parents, err := preset.parentNames()
	if err != nil {
		return "", err
	}
	for _, parent := range parents {
		dir, err := resolveInheritedBinaryDir(parent, byName, visited)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(dir) != "" {
			return dir, nil
		}
	}
	return "", nil
}

func expandCMakePresetMacros(value, root, presetName string) string {
	replacer := strings.NewReplacer(
		"${sourceDir}", root,
		"${presetName}", presetName,
		"${sourceParentDir}", filepath.Dir(root),
		"${sourceDirName}", filepath.Base(root),
	)
	return replacer.Replace(value)
}

// resolveFirmwareArtifact 解析待烧录的固件路径：
//   - 若显式传入 explicitFile，则校验该文件存在后直接返回其绝对路径；
//   - 否则严格查找 <binaryDir>/bin/EGAForge；若不存在则报错并列出构建目录中
//     可烧录的候选文件，引导用户重新构建或通过 --file 指定。
func resolveFirmwareArtifact(binaryDir, explicitFile string) (string, error) {
	if trimmed := strings.TrimSpace(explicitFile); trimmed != "" {
		resolved, err := filepath.Abs(trimmed)
		if err != nil {
			return "", fmt.Errorf("无法解析固件路径 %q: %w", trimmed, err)
		}
		info, err := os.Stat(resolved)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", fmt.Errorf("指定的固件文件不存在: %s", resolved)
			}
			return "", fmt.Errorf("无法访问固件文件 %s: %w", resolved, err)
		}
		if info.IsDir() {
			return "", fmt.Errorf("指定的固件路径是目录，不是文件: %s", resolved)
		}
		return resolved, nil
	}

	expected := filepath.Join(binaryDir, "bin", defaultFirmwareArtifactName)
	if info, err := os.Stat(expected); err == nil && !info.IsDir() {
		return expected, nil
	}

	candidates := discoverFlashableCandidates(binaryDir)
	if len(candidates) > 0 {
		var builder strings.Builder
		fmt.Fprintf(&builder, "未找到默认固件产物 %s。\n在构建目录中发现以下可烧录文件：", expected)
		for _, candidate := range candidates {
			builder.WriteString("\n  - ")
			builder.WriteString(candidate)
		}
		builder.WriteString("\n如需烧录其他固件，请使用 --file <路径> 指定。")
		return "", errors.New(builder.String())
	}
	return "", fmt.Errorf("未找到默认固件产物 %s（请先运行 ega firmware build，或使用 --file <路径> 指定固件文件）", expected)
}

// discoverFlashableCandidates 列出构建目录中可供 OpenOCD 直接烧录的候选固件（.elf/.hex 或无后缀 ELF）。
// 裸 .bin 文件不含加载地址信息，无法直接传给 OpenOCD program 命令，不作为推荐候选。
func discoverFlashableCandidates(binaryDir string) []string {
	dirs := []string{filepath.Join(binaryDir, "bin"), binaryDir}
	seen := make(map[string]bool)
	candidates := make([]string, 0, 4)
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			fullPath := filepath.Join(dir, entry.Name())
			if seen[fullPath] {
				continue
			}
			if isFlashableCandidate(fullPath) {
				seen[fullPath] = true
				candidates = append(candidates, fullPath)
			}
		}
	}
	sort.Strings(candidates)
	return candidates
}

func isFlashableCandidate(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".elf", ".hex":
		return true
	case "":
		return hasELFMagic(path)
	default:
		return false
	}
}

func hasELFMagic(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	var magic [4]byte
	if _, err := io.ReadFull(file, magic[:]); err != nil {
		return false
	}
	return magic[0] == 0x7f && magic[1] == 'E' && magic[2] == 'L' && magic[3] == 'F'
}

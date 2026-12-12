package commands

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"egaforge/studio/internal/cmake"
)

const defaultFirmwareArtifactName = "EGAForge"

// resolveCMakePresetBinaryDir 解析项目根目录的 CMakePresets.json（及可选
// CMakeUserPresets.json），校验目标 configure preset 存在并返回其构建目录绝对路径。
func resolveCMakePresetBinaryDir(root, presetName string) (string, error) {
	presets, err := cmake.Load(root)
	if err != nil {
		return "", err
	}
	cfg, err := presets.Configure(presetName)
	return cfg.BinaryDir, err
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

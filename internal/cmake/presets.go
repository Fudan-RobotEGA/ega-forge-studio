// Package cmake 提供固件构建和项目诊断共享的静态预设解析。
package cmake

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type preset struct {
	Name            string                     `json:"name"`
	Hidden          bool                       `json:"hidden"`
	Inherits        json.RawMessage            `json:"inherits"`
	BinaryDir       string                     `json:"binaryDir"`
	ToolchainFile   string                     `json:"toolchainFile"`
	Cache           map[string]json.RawMessage `json:"cacheVariables"`
	ConfigurePreset string                     `json:"configurePreset"`
}

type Presets struct {
	root             string
	configure, build map[string]preset
}

// Load 保留 CLI 原有行为：用户预设可覆盖同名项目预设。
func Load(root string) (*Presets, error) {
	p := &Presets{root: root, configure: make(map[string]preset), build: make(map[string]preset)}
	for _, name := range []string{"CMakePresets.json", "CMakeUserPresets.json"} {
		file := filepath.Join(root, name)
		data, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			if name == "CMakeUserPresets.json" {
				continue
			}
			return nil, fmt.Errorf("未找到 CMakePresets.json: %s", file)
		}
		if err != nil {
			return nil, err
		}
		var parsed struct {
			Configure []preset `json:"configurePresets"`
			Build     []preset `json:"buildPresets"`
		}
		if err := json.Unmarshal(data, &parsed); err != nil {
			return nil, fmt.Errorf("解析 %s 失败: %w", file, err)
		}
		for _, item := range parsed.Configure {
			p.configure[item.Name] = item
		}
		for _, item := range parsed.Build {
			p.build[item.Name] = item
		}
	}
	return p, nil
}

func (p preset) parents() ([]string, error) {
	if len(p.Inherits) == 0 {
		return nil, nil
	}
	var many []string
	if json.Unmarshal(p.Inherits, &many) == nil {
		return many, nil
	}
	var single string
	if json.Unmarshal(p.Inherits, &single) == nil {
		return []string{single}, nil
	}
	return nil, fmt.Errorf("预设 %q 的 inherits 字段格式无效", p.Name)
}

// 按子项、第一父项、其余父项的优先级取值。递归栈和已访问集合分开，允许菱形继承。
func resolve(items map[string]preset, kind, name string) (preset, error) {
	if item, ok := items[name]; !ok || item.Hidden {
		var available []string
		for key, item := range items {
			if !item.Hidden {
				available = append(available, key)
			}
		}
		sort.Strings(available)
		return preset{}, fmt.Errorf("未找到可用的 %s 预设 %q（可用预设：%s）", kind, name, strings.Join(available, "、"))
	}
	out := preset{Name: name, Cache: make(map[string]json.RawMessage)}
	active, done := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(key string) error {
		if active[key] {
			return fmt.Errorf("%s 预设 %q 存在循环继承：%s", kind, name, key)
		}
		if done[key] {
			return nil
		}
		item, ok := items[key]
		if !ok {
			return fmt.Errorf("%s 预设 %q 继承的预设 %q 不存在", kind, name, key)
		}
		active[key] = true
		if out.BinaryDir == "" {
			out.BinaryDir = item.BinaryDir
		}
		if out.ToolchainFile == "" {
			out.ToolchainFile = item.ToolchainFile
		}
		if out.ConfigurePreset == "" {
			out.ConfigurePreset = item.ConfigurePreset
		}
		for k, v := range item.Cache {
			if _, set := out.Cache[k]; !set {
				out.Cache[k] = v
			}
		}
		parents, err := item.parents()
		if err != nil {
			return err
		}
		for _, parent := range parents {
			if err := visit(parent); err != nil {
				return err
			}
		}
		delete(active, key)
		done[key] = true
		return nil
	}
	err := visit(name)
	return out, err
}

func (p *Presets) BuildConfiguration(name string) (string, error) {
	item, err := resolve(p.build, "build", name)
	return item.ConfigurePreset, err
}

// Configuration 只暴露 CLI 使用的展开后字段。
type Configuration struct {
	BinaryDir, ToolchainFile, Target, Variant string
}

func (p *Presets) Configure(name string) (Configuration, error) {
	item, err := resolve(p.configure, "configure", name)
	if err != nil {
		return Configuration{}, err
	}
	expand := strings.NewReplacer("${sourceDir}", p.root, "${presetName}", name,
		"${sourceParentDir}", filepath.Dir(p.root), "${sourceDirName}", filepath.Base(p.root), "${fileDir}", p.root)
	cache := func(key string) string {
		raw := item.Cache[key]
		var value string
		if json.Unmarshal(raw, &value) != nil {
			var typed struct {
				Value string `json:"value"`
			}
			if json.Unmarshal(raw, &typed) == nil {
				value = typed.Value
			}
		}
		return expand.Replace(value)
	}
	dir := expand.Replace(item.BinaryDir)
	if dir == "" {
		dir = filepath.Join("build", name)
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(p.root, dir)
	}
	toolchain := expand.Replace(item.ToolchainFile)
	if toolchain == "" {
		toolchain = cache("CMAKE_TOOLCHAIN_FILE")
	}
	return Configuration{BinaryDir: filepath.Clean(dir), ToolchainFile: toolchain, Target: cache("EGA_CONFIG_TARGET"), Variant: cache("EGA_FIRMWARE_VARIANT")}, nil
}

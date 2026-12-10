package config

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// 设备型号在 schema、Go 校验器与 GUI 各存一份，任何一份漂移都会让"编辑器
// 能填、校验器拒收"或反过来的配置出现，因此用测试把三份钉在一起。

func readRepoFile(t *testing.T, parts ...string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(append([]string{fixtureRoot(t)}, parts...)...))
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", filepath.Join(parts...), err)
	}
	return raw
}

func schemaDevice(t *testing.T) map[string]any {
	t.Helper()
	var document map[string]any
	if err := yaml.Unmarshal(readRepoFile(t, "config", "schema", "project.schema.yaml"), &document); err != nil {
		t.Fatalf("解析 project.schema.yaml 失败: %v", err)
	}
	defs, _ := document["$defs"].(map[string]any)
	device, ok := defs["device"].(map[string]any)
	if !ok {
		t.Fatalf("schema 缺少 $defs.device")
	}
	return device
}

func schemaEnumTexts(node map[string]any) []string {
	items, _ := node["enum"].([]any)
	values := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			values = append(values, text)
		}
	}
	return values
}

// schemaTypeModelEnum 取 allOf 里 `if type == typeName` 分支收窄后的型号列表。
func schemaTypeModelEnum(t *testing.T, device map[string]any, typeName string) []string {
	t.Helper()
	branches, _ := device["allOf"].([]any)
	for _, branch := range branches {
		entry, _ := branch.(map[string]any)
		condition, _ := entry["if"].(map[string]any)
		properties, _ := condition["properties"].(map[string]any)
		typeProperty, _ := properties["type"].(map[string]any)
		if typeProperty["const"] != typeName {
			continue
		}
		consequence, _ := entry["then"].(map[string]any)
		consequenceProperties, _ := consequence["properties"].(map[string]any)
		model, _ := consequenceProperties["model"].(map[string]any)
		return schemaEnumTexts(model)
	}
	t.Fatalf("schema 里找不到 %s 的型号约束", typeName)
	return nil
}

func schemaModelEnum(t *testing.T, device map[string]any) []string {
	t.Helper()
	properties, _ := device["properties"].(map[string]any)
	model, _ := properties["model"].(map[string]any)
	return schemaEnumTexts(model)
}

var frontendTypePattern = regexp.MustCompile(`\{ type: "([a-z0-9_]+)",[^\n]*models: \[([^\]]*)\]`)

func frontendCatalog(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(studioRoot(t), "src", "studio", "frontend", "src", "configModel.ts"))
	if err != nil {
		t.Fatalf("读取 configModel.ts 失败: %v", err)
	}
	source := string(raw)
	catalog := map[string][]string{}
	for _, match := range frontendTypePattern.FindAllStringSubmatch(source, -1) {
		models := []string{}
		for _, field := range strings.Split(match[2], ",") {
			field = strings.Trim(strings.TrimSpace(field), `"'`)
			if field != "" {
				models = append(models, field)
			}
		}
		catalog[match[1]] = models
	}
	if len(catalog) == 0 {
		t.Fatalf("configModel.ts 里没有解析到 DEVICE_TYPES")
	}
	return catalog
}

func sortedTexts(values ...string) []string {
	cloned := append([]string(nil), values...)
	sort.Strings(cloned)
	return cloned
}

func sortedKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func equalTexts(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func TestSchemaModelEnumsMatchGoCatalogs(t *testing.T) {
	device := schemaDevice(t)
	cases := []struct {
		deviceType string
		catalog    map[string]struct{}
	}{
		{"dji_motor_group", DjiModels},
		{"dm_motor", DmModels},
	}
	for _, testCase := range cases {
		t.Run(testCase.deviceType, func(t *testing.T) {
			want := sortedKeys(testCase.catalog)
			got := sortedTexts(schemaTypeModelEnum(t, device, testCase.deviceType)...)
			if !equalTexts(got, want) {
				t.Errorf("schema 型号 %v 与 Go 列表 %v 不一致", got, want)
			}
		})
	}
}

func TestSchemaGlobalModelEnumIsUnion(t *testing.T) {
	device := schemaDevice(t)
	union := sortedTexts(append(sortedKeys(DjiModels), sortedKeys(DmModels)...)...)
	got := sortedTexts(schemaModelEnum(t, device)...)
	if !equalTexts(got, union) {
		t.Errorf("全局 model 枚举 %v 应为 DJI 与 DM 型号的并集 %v", got, union)
	}
}

func TestFrontendCatalogMatchesGo(t *testing.T) {
	catalog := frontendCatalog(t)

	types := make([]string, 0, len(catalog))
	for deviceType := range catalog {
		types = append(types, deviceType)
	}
	if want := sortedKeys(DeviceTypes); !equalTexts(sortedTexts(types...), want) {
		t.Errorf("GUI 设备类型 %v 与 Go DeviceTypes %v 不一致", sortedTexts(types...), want)
	}

	cases := []struct {
		deviceType string
		catalog    map[string]struct{}
	}{
		{"dji_motor_group", DjiModels},
		{"dm_motor", DmModels},
		{"fsi6x", nil},
		{"dt7", nil},
		{"vt13", nil},
		{"board_comm_can", nil},
		{"board_comm_uart", nil},
		{"usb", nil},
		{"referee", nil},
		{"bmi088", nil},
	}
	for _, testCase := range cases {
		t.Run(testCase.deviceType, func(t *testing.T) {
			want := []string{}
			if testCase.catalog != nil {
				want = sortedKeys(testCase.catalog)
			}
			models, ok := catalog[testCase.deviceType]
			if !ok {
				t.Fatalf("GUI 缺少设备类型 %s", testCase.deviceType)
			}
			if got := sortedTexts(models...); !equalTexts(got, want) {
				t.Errorf("GUI 型号 %v 与 Go 列表 %v 不一致", got, want)
			}
		})
	}
}

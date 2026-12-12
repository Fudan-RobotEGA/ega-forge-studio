package config

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// 设备型号在 Go 校验器与 GUI 各存一份，用测试确保两者保持同步。

var frontendTypePattern = regexp.MustCompile(`\{ type: "([a-z0-9_]+)",[^\n]*models: \[([^\]]*)\]`)

func frontendCatalog(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(studioRoot(t), "studio", "frontend", "src", "configModel.ts"))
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
		{"custom", nil},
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

package utils

import (
	"os"
	"path/filepath"
	"testing"
)

// processEnvironment 把临时目录指到工程内的 build/temp，避免受限终端里
// 编译器读不到 %TEMP% 而直接失败。
func TestProcessEnvironmentRedirectsTemp(t *testing.T) {
	root := t.TempDir()
	environment := processEnvironment(root)

	want := filepath.Join(root, "build", "temp")
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("build/temp 没有创建: %v", err)
	}
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		if got := lastValue(environment, key); got != want {
			t.Fatalf("%s = %q，期望 %q", key, got, want)
		}
	}
}

// lastValue 取环境变量列表里最后一次出现的值，与 os/exec 的取值规则一致。
func lastValue(environment []string, key string) string {
	value := ""
	for _, entry := range environment {
		if len(entry) > len(key) && entry[:len(key)+1] == key+"=" {
			value = entry[len(key)+1:]
		}
	}
	return value
}

package commands

import (
	"bytes"
	"fmt"
	"runtime"
	"testing"
)

func TestVersionCommandIncludesPlatform(t *testing.T) {
	cmd := NewVersionCommand("0.4.3")
	var out bytes.Buffer
	cmd.SetOut(&out)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("version 命令执行失败：%v", err)
	}
	want := fmt.Sprintf("EGA Forge Host CLI 0.4.3 (%s/%s)\n", runtime.GOOS, runtime.GOARCH)
	if out.String() != want {
		t.Fatalf("输出 = %q，期望 %q", out.String(), want)
	}
}

package commands

import "testing"

// 比赛固件默认走 -O2 的 arm-release，Bench 固定在 Debug 的 arm-bench。
func TestFirmwarePreset(t *testing.T) {
	cases := []struct {
		target  string
		profile string
		want    string
	}{
		{"robot", "release", "arm-release"},
		{"robot", "debug", "arm-debug"},
		{"test", "release", "arm-bench"},
	}
	for _, c := range cases {
		got, err := firmwarePreset(c.target, c.profile)
		if err != nil {
			t.Fatalf("%s/%s: %v", c.target, c.profile, err)
		}
		if got != c.want {
			t.Fatalf("%s/%s: got %q want %q", c.target, c.profile, got, c.want)
		}
	}
	if _, err := firmwarePreset("robot", "fast"); err == nil {
		t.Fatal("未知配置应报错")
	}
	if _, err := firmwarePreset("test", "debug"); err == nil {
		t.Fatal("Bench 目标不接受 debug 配置")
	}
}

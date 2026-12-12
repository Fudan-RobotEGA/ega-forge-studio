package syncrules

import "testing"

func TestCompileAndMatch(t *testing.T) {
	rules, err := Compile([]string{" _cmake/ ", "", "CMakeLists.txt", "_egadapter/**/*.hpp", "config/a?.yaml"})
	if err != nil {
		t.Fatalf("Compile 失败: %v", err)
	}
	if len(rules) != 4 {
		t.Fatalf("期望 4 条规则，实际 %d", len(rules))
	}
	if rules[0].Raw != "_cmake/" || rules[0].HasGlob {
		t.Fatalf("规则 0 解析异常: %+v", rules[0])
	}
	if !rules[2].HasGlob {
		t.Fatalf("通配符标记应为 true: %+v", rules[2])
	}

	cases := []struct {
		ruleIdx int
		path    string
		want    bool
	}{
		{0, "_cmake/arm.cmake", true},
		{0, "_cmake/sub/a.cmake", true},
		{0, "_cmake", false},
		{1, "CMakeLists.txt", true},
		{1, "sub/CMakeLists.txt", false},
		{2, "_egadapter/a.hpp", true},
		{2, "_egadapter/sub/deep/b.hpp", true},
		{2, "_egadapter/sub/b.cpp", false},
		{3, "config/a1.yaml", true},
		{3, "config/a12.yaml", false},
	}
	for _, tc := range cases {
		if got := rules[tc.ruleIdx].Matches(tc.path); got != tc.want {
			t.Errorf("rule %q Matches(%q) = %v, want %v", rules[tc.ruleIdx].Raw, tc.path, got, tc.want)
		}
	}
}

func TestCompileRejectsInvalidRules(t *testing.T) {
	for _, raw := range []string{
		`_cmake\arm.cmake`,
		`/etc/passwd`,
		`C:/Windows/win.ini`,
		`../outside`,
		`.`,
		`.git/config`,
		`bad[class`,
	} {
		if _, _, err := CompileOne(raw); err == nil {
			t.Errorf("非法规则 %q 应报错", raw)
		}
	}
}

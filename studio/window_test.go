package main

import (
	"path/filepath"
	"testing"
)

func TestWindowGeometryValidation(t *testing.T) {
	cases := []struct {
		name     string
		geometry windowGeometry
		want     bool
	}{
		{"正常", windowGeometry{Width: 1360, Height: 860, X: 120, Y: 80}, true},
		{"多屏负坐标", windowGeometry{Width: 1360, Height: 860, X: -1600, Y: -200}, true},
		{"宽度过小", windowGeometry{Width: 400, Height: 860}, false},
		{"高度过小", windowGeometry{Width: 1360, Height: 200}, false},
		{"宽度过大", windowGeometry{Width: 20000, Height: 900}, false},
		{"坐标异常", windowGeometry{Width: 1360, Height: 860, X: -99999}, false},
		{"全零", windowGeometry{}, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := test.geometry.valid(); got != test.want {
				t.Fatalf("valid() = %v, 期望 %v（%+v）", got, test.want, test.geometry)
			}
		})
	}
}

func TestWindowGeometryRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "window.json")
	want := windowGeometry{Width: 1288, Height: 812, X: 64, Y: -32, Maximised: true}
	if err := saveWindowGeometry(path, want); err != nil {
		t.Fatalf("saveWindowGeometry: %v", err)
	}
	got, ok := loadWindowGeometry(path)
	if !ok {
		t.Fatal("loadWindowGeometry 未读到刚写入的几何")
	}
	if got != want {
		t.Fatalf("读回 %+v，期望 %+v", got, want)
	}
}

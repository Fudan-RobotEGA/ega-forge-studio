package main

import (
	"testing"

	"egaforge/studio/internal/session"
)

func TestEmitCountsOnlyFrames(t *testing.T) {
	app := NewApp(false)
	var received []session.Event
	app.sink = func(event session.Event) { received = append(received, event) }
	app.emit(session.Event{Kind: "frame"})
	app.emit(session.Event{Kind: "status"})
	app.emit(session.Event{Kind: "frame"})
	if got := app.EmittedFrames(); got != 2 {
		t.Errorf("帧计数 = %d，期望 2（只统计 frame 事件）", got)
	}
	if len(received) != 3 {
		t.Errorf("sink 收到 %d 个事件，期望 3", len(received))
	}
}

// TestSetDemoAlwaysClears 切换数据源必须发 clear，否则旧数据会留在曲线上。
func TestSetDemoAlwaysClears(t *testing.T) {
	app, _ := newEditor(t, editorManifestText)
	var kinds []string
	app.sink = func(event session.Event) { kinds = append(kinds, event.Kind) }
	if err := app.SetDemo(true); err != nil {
		t.Fatalf("打开演示模式失败: %v", err)
	}
	if err := app.SetDemo(false); err != nil {
		t.Fatalf("关闭演示模式失败: %v", err)
	}
	if len(kinds) != 2 || kinds[0] != "clear" || kinds[1] != "clear" {
		t.Errorf("事件序列 = %v，期望 [clear clear]", kinds)
	}
	if app.Demo() {
		t.Error("关闭后演示标志应为 false")
	}
	if got := app.status().Connected; got {
		t.Error("关闭演示后不应报告已连接")
	}
}

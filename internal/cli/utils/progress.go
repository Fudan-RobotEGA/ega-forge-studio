package utils

import (
	"fmt"
	"strings"
	"time"

	"egaforge/studio/internal/daq"
)

// CaptureProgress 把一次采集压成一行：终端里原地刷新，重定向时每 5 秒打一行。
type CaptureProgress struct {
	terminal bool
	interval time.Duration
	last     time.Time
	started  bool
	width    int
}

// NewCaptureProgress 根据当前终端选择进度刷新频率。
func NewCaptureProgress() *CaptureProgress {
	progress := &CaptureProgress{terminal: StdoutIsTTY()}
	if progress.terminal {
		progress.interval = 250 * time.Millisecond
	} else {
		progress.interval = 5 * time.Second
	}
	return progress
}

// Update 是 daq.CaptureOptions.Progress 的回调，自己再做一层节流。
func (progress *CaptureProgress) Update(state daq.Progress) {
	now := time.Now()
	if progress.started && now.Sub(progress.last) < progress.interval {
		return
	}
	progress.started = true
	progress.last = now
	line := formatCaptureProgress(state)
	if !progress.terminal {
		fmt.Println(line)
		return
	}
	width := displayWidth(line)
	if width < progress.width {
		line += strings.Repeat(" ", progress.width-width)
	}
	if width > progress.width {
		progress.width = width
	}
	fmt.Printf("\r%s", line)
}

// Finish 擦掉原地刷新的那一行，让后续摘要从行首开始打印。
func (progress *CaptureProgress) Finish() {
	if progress.terminal && progress.width > 0 {
		fmt.Printf("\r%s\r", strings.Repeat(" ", progress.width))
		progress.width = 0
	}
}

// formatCaptureProgress 渲染一行进度；数字宽度固定，避免终端里抖动。
func formatCaptureProgress(state daq.Progress) string {
	line := fmt.Sprintf("  采集 %5.1f /%5.1f 秒 · %7d 样本 · %5d 块 · %5.0f Hz",
		state.Elapsed.Seconds(), state.Total.Seconds(), state.Samples, state.Blocks, state.RateHz)
	if state.TimedOut {
		line += " · 收尾中"
	} else if state.SinceSample > 1500*time.Millisecond {
		line += fmt.Sprintf(" · 已 %.1f 秒没有新数据", state.SinceSample.Seconds())
	}
	if state.MissingFrames > 0 || state.DroppedSamples > 0 {
		line += fmt.Sprintf(" · 丢块 %d｜丢样 %d", state.MissingFrames, state.DroppedSamples)
	}
	return line
}

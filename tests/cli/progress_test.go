package utils

import (
	"strings"
	"testing"
	"time"

	"egaforge/studio/src/core/daq"
)

func TestFormatCaptureProgress(t *testing.T) {
	line := formatCaptureProgress(daq.Progress{
		Elapsed: 3 * time.Second,
		Total:   10 * time.Second,
		Samples: 2400,
		Blocks:  343,
		RateHz:  800,
	})
	if !strings.Contains(line, "3.0") || !strings.Contains(line, "10.0") {
		t.Fatalf("进度行应带已用与总时长: %q", line)
	}
	if !strings.Contains(line, "2400") || !strings.Contains(line, "800 Hz") {
		t.Fatalf("进度行应带样本数与速率: %q", line)
	}
	if strings.Contains(line, "没有新数据") || strings.Contains(line, "丢块") {
		t.Fatalf("正常进度不应带告警: %q", line)
	}

	line = formatCaptureProgress(daq.Progress{
		Elapsed:        2 * time.Second,
		Total:          10 * time.Second,
		Samples:        1600,
		SinceSample:    5 * time.Second,
		MissingFrames:  2,
		DroppedSamples: 14,
	})
	if !strings.Contains(line, "没有新数据") {
		t.Fatalf("长时间没有样本时应提示: %q", line)
	}
	if !strings.Contains(line, "丢块 2") || !strings.Contains(line, "丢样 14") {
		t.Fatalf("有丢块丢样时应提示: %q", line)
	}

	line = formatCaptureProgress(daq.Progress{Elapsed: 11 * time.Second, Total: 10 * time.Second, TimedOut: true})
	if !strings.Contains(line, "收尾中") {
		t.Fatalf("超时后应提示收尾中: %q", line)
	}
}

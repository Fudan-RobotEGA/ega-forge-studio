package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// 默认与下限尺寸。默认值要在 1366×768 的笔电上放得下，
// 所以不能沿用早期 1480×920 的「大屏开发机」假设。
const (
	defaultWindowWidth  = 1360
	defaultWindowHeight = 860
	minimumWindowWidth  = 900
	minimumWindowHeight = 560

	// maxWindowDimension 用来丢弃明显损坏的几何数据，
	// 而不是让窗口恢复到屏幕之外。
	maxWindowDimension = 8192
)

// windowGeometry 是持久化的窗口尺寸与位置。
// Maximised 为真时 Width/Height 记录的是最大化之前的尺寸。
type windowGeometry struct {
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Maximised bool `json:"maximised,omitempty"`
}

// valid 判断几何数据是否可用：过小、过大或坐标异常的值一律丢弃。
func (g windowGeometry) valid() bool {
	if g.Width < minimumWindowWidth || g.Height < minimumWindowHeight {
		return false
	}
	if g.Width > maxWindowDimension || g.Height > maxWindowDimension {
		return false
	}
	if g.X < -maxWindowDimension || g.X > maxWindowDimension {
		return false
	}
	if g.Y < -maxWindowDimension || g.Y > maxWindowDimension {
		return false
	}
	return true
}

// windowStatePath 返回窗口几何的保存位置；取不到用户配置目录时退回临时目录。
func windowStatePath() string {
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "ega-forge-studio", "window.json")
}

// loadWindowGeometry 读取上次的窗口几何；文件缺失、损坏或数值不合理时返回 false。
func loadWindowGeometry(path string) (windowGeometry, bool) {
	content, err := os.ReadFile(path)
	if err != nil {
		return windowGeometry{}, false
	}
	var geometry windowGeometry
	if err := json.Unmarshal(content, &geometry); err != nil {
		return windowGeometry{}, false
	}
	if !geometry.valid() {
		return windowGeometry{}, false
	}
	return geometry, true
}

// saveWindowGeometry 覆盖写入窗口几何；失败只影响下次启动的默认尺寸，不打断退出流程。
func saveWindowGeometry(path string, geometry windowGeometry) error {
	if !geometry.valid() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	content, err := json.MarshalIndent(geometry, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(content, '\n'), 0o644)
}

// applyWindowGeometry 在启动时恢复上次的尺寸与位置。
// 窗口在 OnStartup 之前就已经建好，因此这里调用的都是既成窗口的操作。
func applyWindowGeometry(ctx context.Context) {
	geometry, ok := loadWindowGeometry(windowStatePath())
	if !ok {
		return
	}
	runtime.WindowSetSize(ctx, geometry.Width, geometry.Height)
	runtime.WindowSetPosition(ctx, geometry.X, geometry.Y)
	if geometry.Maximised {
		runtime.WindowMaximise(ctx)
	}
}

// trackWindowGeometry 定时记录「未最大化」的几何。
// 直接读当前尺寸在最大化状态下拿到的是全屏尺寸，所以要持续采样正常态。
func (a *App) trackWindowGeometry(ctx context.Context) {
	a.windowMu.Lock()
	if a.windowStop != nil {
		a.windowMu.Unlock()
		return
	}
	stop := make(chan struct{})
	a.windowStop = stop
	a.windowMu.Unlock()

	a.captureWindowGeometry(ctx)
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				a.captureWindowGeometry(ctx)
			}
		}
	}()
}

// captureWindowGeometry 在窗口处于正常状态时记下当前几何。
func (a *App) captureWindowGeometry(ctx context.Context) {
	if ctx == nil {
		return
	}
	if runtime.WindowIsMaximised(ctx) || runtime.WindowIsFullscreen(ctx) || runtime.WindowIsMinimised(ctx) {
		return
	}
	width, height := runtime.WindowGetSize(ctx)
	x, y := runtime.WindowGetPosition(ctx)
	geometry := windowGeometry{Width: width, Height: height, X: x, Y: y}
	if !geometry.valid() {
		return
	}
	a.windowMu.Lock()
	a.window = geometry
	a.windowMu.Unlock()
}

// persistWindowGeometry 在退出前保存窗口几何并停掉采样协程。
func (a *App) persistWindowGeometry(ctx context.Context) {
	a.windowMu.Lock()
	stop := a.windowStop
	a.windowStop = nil
	a.windowMu.Unlock()
	if stop != nil {
		close(stop)
	}
	if ctx == nil {
		return
	}
	a.captureWindowGeometry(ctx)
	a.windowMu.Lock()
	geometry := a.window
	a.windowMu.Unlock()
	if !geometry.valid() {
		return
	}
	geometry.Maximised = runtime.WindowIsMaximised(ctx)
	_ = saveWindowGeometry(windowStatePath(), geometry)
}

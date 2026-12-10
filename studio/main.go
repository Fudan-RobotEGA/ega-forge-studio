// ega-studio 是 EGA Forge 的 Windows 图形上位机（Wails + WebView2）。
package main

import (
	"embed"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	demo := false
	for _, argument := range os.Args[1:] {
		if argument == "--demo" || argument == "-demo" {
			demo = true
		}
	}
	app := NewApp(demo)
	err := wails.Run(&options.App{
		Title:            "EGA Forge Studio",
		Width:            defaultWindowWidth,
		Height:           defaultWindowHeight,
		MinWidth:         minimumWindowWidth,
		MinHeight:        minimumWindowHeight,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 11, G: 18, B: 32, A: 1},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind:             []any{app},
	})
	if err != nil {
		println("EGA Forge Studio 启动失败:", err.Error())
	}
}

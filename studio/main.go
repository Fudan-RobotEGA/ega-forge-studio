// ega-studio 是 EGA Forge 的 Windows 图形上位机（Wails + WebView2）。
package main

import (
	"embed"
	"flag"
	"io"
	"os"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

// Version 在发行构建时与同版 CLI 一起注入。
var Version = "dev"

func appFromArgs(args []string) *App {
	flags := flag.NewFlagSet("ega-studio", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", "", "包含 egaproject.toml 的工程根目录")
	demo := flags.Bool("demo", false, "启动时使用演示数据")
	err := flags.Parse(args)
	app := NewApp(*demo)
	app.launchRoot = *root
	if err != nil {
		app.loadError = "启动参数错误：" + err.Error()
	}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "root" && strings.TrimSpace(*root) == "" {
			app.loadError = "--root 需要指定工程根目录"
		}
	})
	return app
}

func main() {
	app := appFromArgs(os.Args[1:])
	err := wails.Run(&options.App{
		Title:            "EGA Forge Studio",
		Width:            defaultWindowWidth,
		Height:           defaultWindowHeight,
		MinWidth:         minimumWindowWidth,
		MinHeight:        minimumWindowHeight,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 11, G: 18, B: 32, A: 1},
		OnStartup:        app.startup,
		OnBeforeClose:    app.beforeClose,
		OnShutdown:       app.shutdown,
		Bind:             []any{app},
	})
	if err != nil {
		println("EGA Forge Studio 启动失败:", err.Error())
	}
}

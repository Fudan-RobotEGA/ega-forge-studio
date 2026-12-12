// ega 是 EGA Forge 的命令行入口。
package main

import (
	"os"

	"egaforge/studio/internal/cli"
)

// Version 由构建期注入：go build -ldflags "-X main.Version=<VERSION>".
var Version = "0.6.0-dev"

func main() {
	os.Exit(cli.Execute(Version))
}

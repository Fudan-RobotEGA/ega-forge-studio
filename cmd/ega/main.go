// ega 是 EGA Forge 的命令行入口。
package main

import (
	"os"

	"egaforge/studio/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}

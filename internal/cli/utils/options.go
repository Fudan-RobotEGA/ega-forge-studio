package utils

// Options 是根命令与各子命令共用的全局选项，由根命令绑定参数。
type Options struct {
	Root            string
	Target          string
	Format          string
	SkipUpdateCheck bool
	CLIVersion      string
}

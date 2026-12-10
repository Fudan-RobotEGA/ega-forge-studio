package commands

import "github.com/spf13/cobra"

// NewCompletionCommand 提供中文帮助，补全脚本仍由 Cobra 生成。
func NewCompletionCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "completion",
		Short: "生成命令行自动补全脚本",
		Long: "为 Bash、Zsh、Fish 或 PowerShell 生成命令行自动补全脚本。\n" +
			"各子命令的帮助信息包含对应脚本的加载和安装方法。",
		Args:              cobra.NoArgs,
		ValidArgsFunction: cobra.NoFileCompletions,
	}
	for _, shell := range []struct {
		name  string
		title string
		help  string
	}{
		{"bash", "Bash", bashCompletionHelp},
		{"zsh", "Zsh", zshCompletionHelp},
		{"fish", "Fish", fishCompletionHelp},
		{"powershell", "PowerShell", powershellCompletionHelp},
	} {
		var noDescriptions bool
		child := &cobra.Command{
			Use:                   shell.name,
			Short:                 "生成 " + shell.title + " 自动补全脚本",
			Long:                  shell.help,
			Args:                  cobra.NoArgs,
			ValidArgsFunction:     cobra.NoFileCompletions,
			DisableFlagsInUseLine: shell.name == "bash",
			RunE: func(cmd *cobra.Command, _ []string) error {
				root, out := cmd.Root(), cmd.OutOrStdout()
				switch cmd.Name() {
				case "bash":
					return root.GenBashCompletionV2(out, !noDescriptions)
				case "zsh":
					if noDescriptions {
						return root.GenZshCompletionNoDesc(out)
					}
					return root.GenZshCompletion(out)
				case "fish":
					return root.GenFishCompletion(out, !noDescriptions)
				default: // powershell
					if noDescriptions {
						return root.GenPowerShellCompletion(out)
					}
					return root.GenPowerShellCompletionWithDesc(out)
				}
			},
		}
		child.Flags().BoolVar(&noDescriptions, "no-descriptions", false, "隐藏补全项的说明文字")
		command.AddCommand(child)
	}
	return command
}

const bashCompletionHelp = `生成 Bash 的命令行自动补全脚本。

需要安装 bash-completion，可通过系统的软件包管理器安装。

在当前终端会话中加载补全脚本：

	source <(ega completion bash)

为后续会话安装补全脚本，按操作系统执行以下命令：

Linux：

	ega completion bash > /etc/bash_completion.d/ega

macOS：

	ega completion bash > $(brew --prefix)/etc/bash_completion.d/ega

重新打开终端后生效。
`

const zshCompletionHelp = `生成 Zsh 的命令行自动补全脚本。

如果尚未启用 Zsh 补全功能，可执行以下命令：

	echo "autoload -U compinit; compinit" >> ~/.zshrc

在当前终端会话中加载补全脚本：

	source <(ega completion zsh)

为后续会话安装补全脚本，按操作系统执行以下命令：

Linux：

	ega completion zsh > "${fpath[1]}/_ega"

macOS：

	ega completion zsh > $(brew --prefix)/share/zsh/site-functions/_ega

重新打开终端后生效。
`

const fishCompletionHelp = `生成 Fish 的命令行自动补全脚本。

在当前终端会话中加载补全脚本：

	ega completion fish | source

为后续会话安装补全脚本：

	ega completion fish > ~/.config/fish/completions/ega.fish

重新打开终端后生效。
`

const powershellCompletionHelp = `生成 PowerShell 的命令行自动补全脚本。

在当前 PowerShell 会话中加载补全脚本：

	ega completion powershell | Out-String | Invoke-Expression

要在新会话中自动加载，请将 ega completion powershell 生成的脚本内容添加到
PowerShell 配置文件（$PROFILE）中。
`

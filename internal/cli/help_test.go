package cli

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"unicode"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
)

func TestChineseHelpDescriptions(t *testing.T) {
	root := newRootCommand(&utils.Options{}, testVersion)
	var check func(*cobra.Command)
	check = func(command *cobra.Command) {
		t.Run(command.CommandPath(), func(t *testing.T) {
			flag := command.Flags().Lookup("help")
			if flag == nil || flag.Usage != "帮助信息" {
				t.Fatalf("--help 说明 = %v，期望帮助信息", flag)
			}
			if !strings.ContainsFunc(command.Short, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
				t.Fatalf("命令摘要缺少中文：%q", command.Short)
			}
			var output bytes.Buffer
			command.SetOut(&output)
			if err := command.Help(); err != nil {
				t.Fatal(err)
			}
			help := output.String()
			for _, english := range []string{
				"help for ", "Help about any command", "Help provides help", "Simply type ",
				"for more information about a command",
				"Generate the autocompletion script", "See each sub-command",
				"disable completion descriptions", "To load completions",
				"This script depends", "If it is not installed", "If shell completion",
				"to enable it.", "You will need to start", "to your powershell profile.",
			} {
				if strings.Contains(help, english) {
					t.Errorf("帮助残留英文说明 %q：\n%s", english, help)
				}
			}
			// 本次仅翻译说明文字，保留原有模板和参数表示。
			for _, text := range []string{"Usage:", "Flags:", "--help", "帮助信息"} {
				if !strings.Contains(help, text) {
					t.Errorf("帮助缺少 %q：\n%s", text, help)
				}
			}
		})
		for _, child := range command.Commands() {
			check(child)
		}
	}
	check(root)
}

func TestHelpCommandMatchesHelpFlag(t *testing.T) {
	var outputs []string
	for _, args := range [][]string{
		{"help", "completion", "powershell"},
		{"completion", "powershell", "--help"},
	} {
		root := newRootCommand(&utils.Options{}, testVersion)
		var output bytes.Buffer
		root.SetOut(&output)
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		outputs = append(outputs, output.String())
	}
	if outputs[0] != outputs[1] {
		t.Fatalf("help 子命令与 --help 输出不同：\n%s\n%s", outputs[0], outputs[1])
	}
}

func TestCompletionScriptsUseCobraGenerators(t *testing.T) {
	for _, shell := range []struct {
		name     string
		generate func(*cobra.Command, io.Writer, bool) error
	}{
		{"bash", func(root *cobra.Command, out io.Writer, descriptions bool) error {
			return root.GenBashCompletionV2(out, descriptions)
		}},
		{"zsh", func(root *cobra.Command, out io.Writer, descriptions bool) error {
			if descriptions {
				return root.GenZshCompletion(out)
			}
			return root.GenZshCompletionNoDesc(out)
		}},
		{"fish", func(root *cobra.Command, out io.Writer, descriptions bool) error {
			return root.GenFishCompletion(out, descriptions)
		}},
		{"powershell", func(root *cobra.Command, out io.Writer, descriptions bool) error {
			if descriptions {
				return root.GenPowerShellCompletionWithDesc(out)
			}
			return root.GenPowerShellCompletion(out)
		}},
	} {
		for _, descriptions := range []bool{true, false} {
			name := shell.name
			args := []string{"completion", shell.name}
			if !descriptions {
				name += "/no-descriptions"
				args = append(args, "--no-descriptions")
			}
			t.Run(name, func(t *testing.T) {
				root := newRootCommand(&utils.Options{}, testVersion)
				var got, want bytes.Buffer
				root.SetOut(&got)
				root.SetArgs(args)
				if err := root.Execute(); err != nil {
					t.Fatal(err)
				}
				if err := shell.generate(root, &want, descriptions); err != nil {
					t.Fatal(err)
				}
				if got.Len() == 0 || !bytes.Equal(got.Bytes(), want.Bytes()) {
					t.Fatal("补全脚本与 Cobra 生成结果不同")
				}
				command, _, err := root.Find([]string{"completion", shell.name})
				if err != nil {
					t.Fatal(err)
				}
				if flag := command.Flags().Lookup("no-descriptions"); flag == nil || flag.Usage != "隐藏补全项的说明文字" {
					t.Fatalf("--no-descriptions 说明 = %v", flag)
				}
			})
		}
	}
}

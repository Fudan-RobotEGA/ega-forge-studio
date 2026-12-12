package commands

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/doctor"
	"egaforge/studio/internal/projectinit"
)

// NewInitCommand 默认只初始化本地项目，发布需单独申请并交互确认。
func NewInitCommand(settings *utils.Options) *cobra.Command {
	var opts initCommandOptions
	cmd := &cobra.Command{
		Use:     "init [dir]",
		Short:   "在空目录创建 EGA-Forge 项目，或将现有模板转换为业务项目",
		Long:    "默认仅初始化本地项目。新建项目时从上游获取模板；已有业务项目保持原样。\n使用 --publish 可在两次交互确认后发布到 GitHub 私有仓库。",
		Args:    cobra.MaximumNArgs(1),
		Example: "  ega init\n  ega init RM2027_Infantry_Chassis --yes\n  ega init --upstream ../EGA-Forge --version v0.5.0\n  ega init --publish",
		RunE: func(cmd *cobra.Command, args []string) error {
			run := opts
			run.TargetDir = settings.Root
			if len(args) > 0 {
				if strings.TrimSpace(args[0]) == "" {
					return errors.New("请指定有效的项目目录")
				}
				run.TargetDir = args[0]
			}
			run.interactive = stdinIsTTY() && utils.StdoutIsTTY()
			return runInit(cmd.OutOrStdout(), cmd.InOrStdin(), settings, run)
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.Name, "name", "", "项目名称（推荐格式 RM20xx_xxx，默认取目标目录名）")
	f.StringVar(&opts.Description, "description", "", "项目简介（建议 20 字以上）")
	f.StringVar(&opts.MCU, "mcu", "", "目标 MCU 型号（默认保留模板配置）")
	f.StringVar(&opts.Version, "version", "", "模板版本（默认最新稳定版，需 >= v0.5.0）")
	f.StringVar(&opts.Upstream, "upstream", "", "上游模板仓库地址或本地路径（默认使用官方仓库）")
	f.BoolVar(&opts.NoGit, "no-git", false, "跳过本地 Git 初始化")
	f.BoolVar(&opts.NoGenerate, "no-generate", false, "跳过首次代码生成")
	f.BoolVar(&opts.Yes, "yes", false, "使用默认值确认本地初始化（发布与文件覆盖仍需确认）")
	f.BoolVar(&opts.Publish, "publish", false, "交互确认后发布到 GitHub 私有仓库")
	f.StringVar(&opts.Owner, "owner", "", "发布到指定 GitHub 组织或个人账号（配合 --publish）")
	return cmd
}

type initCommandOptions struct {
	TargetDir, Name, Description, MCU, Version, Upstream, Owner string
	NoGit, NoGenerate, Yes, Publish                             bool
	interactive                                                 bool
	githubClient                                                *projectinit.GitHubClient
}

var errInitCanceled = errors.New("用户取消操作")

type initPrompt struct {
	out io.Writer
	in  *bufio.Reader
}

func (p initPrompt) read() (string, error) {
	line, err := p.in.ReadString('\n')
	if errors.Is(err, io.EOF) {
		return "", errInitCanceled
	}
	return strings.TrimSpace(line), err
}

func (p initPrompt) text(label, fallback string) (string, error) {
	fmt.Fprintf(p.out, "%s（按回车默认：%s）：", label, firstNonEmpty(fallback, "留空"))
	line, err := p.read()
	return firstNonEmpty(line, fallback), err
}

func (p initPrompt) confirm(question string, defaultYes bool) error {
	hint := "[y/N]（按回车默认：否）"
	if defaultYes {
		hint = "[Y/n]（按回车默认：是）"
	}
	for {
		fmt.Fprintf(p.out, "%s %s ", question, hint)
		line, err := p.read()
		if err != nil {
			return err
		}
		switch strings.ToLower(line) {
		case "":
			if defaultYes {
				return nil
			}
			return errInitCanceled
		case "y", "yes":
			return nil
		case "n", "no":
			return errInitCanceled
		default:
			fmt.Fprintln(p.out, "请输入 y 或 n。")
		}
	}
}

func inspectInitTarget(dir, version string) (*projectinit.DirStatus, error) {
	st, err := projectinit.InspectDir(dir, version)
	if err != nil {
		return nil, err
	}
	if st.Mode == projectinit.ModeTemplate && st.HasGitDir {
		if err := checkInitGitRoot(st.Root); err != nil {
			return nil, err
		}
		for _, args := range [][]string{{"rev-list", "--all", "--reflog", "--max-count=1"}, {"ls-files", "--stage"}} {
			result, err := initGit(st.Root, args...)
			if err != nil || result != "" {
				return nil, errors.New("仅含 .git 的目录必须是没有提交历史和暂存文件的空仓库")
			}
		}
	}
	return st, nil
}

func runInit(out io.Writer, in io.Reader, settings *utils.Options, opts initCommandOptions) error {
	st, err := inspectInitTarget(opts.TargetDir, settings.CLIVersion)
	if err != nil {
		return err
	}
	if opts.Owner != "" && !opts.Publish {
		return errors.New("--owner 需配合 --publish 使用")
	}
	if opts.Publish && !opts.interactive {
		return errors.New("--publish 需要在交互式终端中运行并确认两次")
	}
	if opts.Publish && opts.NoGit {
		return errors.New("--publish 需要本地 Git 仓库，请移除 --no-git")
	}
	if st.Mode != projectinit.ModeRobot || opts.Publish {
		for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"} {
			if os.Getenv(key) != "" {
				return fmt.Errorf("请先清除 %s 环境变量，避免修改其他 Git 仓库", key)
			}
		}
	}
	p := initPrompt{out: out, in: bufio.NewReader(in)}
	var files []string
	if st.Mode == projectinit.ModeRobot {
		fmt.Fprintf(out, "当前目录已是 EGA-Forge 业务项目：%s（框架版本 %s，默认目标 %s），无需重复初始化。\n", st.Manifest.Project.Name, st.Manifest.Forge.Version, st.Manifest.Targets.Default)
	} else {
		files, err = initializeLocal(p, st, settings.CLIVersion, opts)
		if errors.Is(err, errInitCanceled) {
			fmt.Fprintln(out, "已取消初始化。")
			return nil
		}
		if err != nil {
			return err
		}
	}
	if !opts.Publish {
		return nil
	}
	err = publishInit(p, st, opts, files)
	if errors.Is(err, errInitCanceled) {
		fmt.Fprintln(out, "已取消发布，保留本地项目。")
		return nil
	}
	return err
}

func initializeLocal(p initPrompt, st *projectinit.DirStatus, cliVersion string, opts initCommandOptions) ([]string, error) {
	adopt := st.Mode == projectinit.ModeAdopt
	if adopt {
		if opts.Version != "" {
			if cmp, ok := config.CompareSemVerStrings(opts.Version, st.Manifest.Forge.Version); !ok || cmp != 0 {
				return nil, fmt.Errorf("当前模板版本为 %s，与 --version %s 不符", st.Manifest.Forge.Version, opts.Version)
			}
		}
		fmt.Fprintf(p.out, "检测到 EGA-Forge 模板：%s（版本 %s）\n", st.Root, st.Manifest.Forge.Version)
		if !opts.Yes {
			if !opts.interactive {
				return nil, errors.New("非交互终端请使用 --yes 确认将模板转换为业务项目")
			}
			if err := p.confirm("是否将当前模板转换为业务项目？", true); err != nil {
				return nil, err
			}
		}
	}
	name, desc := strings.TrimSpace(opts.Name), strings.TrimSpace(opts.Description)
	if name == "" {
		name = filepath.Base(st.Root)
		if opts.interactive && !opts.Yes {
			var err error
			fmt.Fprintln(p.out, "项目名称推荐格式：RM20xx_xxx，例如 RM2027_Infantry_Chassis。")
			fmt.Fprintln(p.out, "20xx 表示赛季序号，xxx 建议写明兵种、项目名称等信息。")
			name, err = p.text("项目名称", name)
			if err != nil {
				return nil, err
			}
		}
	}
	if desc == "" && opts.interactive && !opts.Yes {
		var err error
		desc, err = p.text("项目简介，建议 20 字以上", "")
		if err != nil {
			return nil, err
		}
	}
	upstream := strings.TrimSpace(opts.Upstream)
	if strings.Contains(upstream, "://") {
		u, err := url.Parse(upstream)
		if err != nil || (u.User != nil && (u.Scheme != "ssh" || u.User.String() != "git")) || u.RawQuery != "" {
			return nil, errors.New("上游地址会写入项目清单，请使用不含凭据或查询参数的仓库地址")
		}
	} else if upstream != "" && !strings.HasPrefix(upstream, "git@") {
		var err error
		upstream, err = filepath.Abs(upstream)
		if err != nil {
			return nil, err
		}
	}
	update := config.ManifestInitUpdate{Name: name, Type: config.ProjectTypeRobot, Description: &desc, MCU: opts.MCU, Upstream: upstream}
	m := st.Manifest
	if adopt {
		current, err := inspectInitTarget(st.Root, cliVersion)
		if err != nil {
			return nil, err
		}
		if current.Mode != st.Mode || current.Root != st.Root || current.Manifest.Forge != m.Forge || current.HasGitDir != st.HasGitDir {
			return nil, errors.New("模板目录或版本已发生变化，请重新执行 ega init")
		}
		m = current.Manifest
	} else {
		stage, tag, err := fetchInitTemplate(p.out, firstNonEmpty(upstream, config.DefaultUpstream), opts.Version)
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(stage)
		m, err = projectinit.LoadProject(stage, cliVersion)
		if err != nil {
			return nil, err
		}
		if m.Project.Type != config.ProjectTypeForge {
			return nil, errors.New("上游项目类型必须为 forge，请检查模板仓库")
		}
		update.ForgeVersion = tag
	}
	var files []string
	if !opts.NoGenerate {
		var err error
		files, err = generateInitTarget(p, m, adopt, opts.interactive)
		if err != nil {
			return nil, err
		}
	}
	if err := config.UpdateManifestForInit(m.Root, update); err != nil {
		return nil, err
	}
	files = append(files, config.ManifestFileName)
	if !adopt {
		// 下载和生成期间用户可能已在目标目录中创建文件。
		current, err := inspectInitTarget(st.Root, cliVersion)
		if err != nil {
			return nil, err
		}
		if current.Mode != st.Mode || current.HasGitDir != st.HasGitDir || current.Root != st.Root {
			return nil, errors.New("目标目录已发生变化，请重新执行 ega init")
		}
		files, err = projectinit.CopyTemplate(st.Root, m.Root)
		if err != nil {
			return nil, fmt.Errorf("安装模板失败：%w", err)
		}
	}
	m, err := config.LoadManifest(st.Root)
	if err != nil {
		return nil, err
	}
	st.Manifest = m
	gitStatus := "保留现有仓库"
	if !st.HasGitDir {
		gitStatus = "已跳过"
		if !opts.NoGit {
			if _, err := initGit(st.Root, "init", "-b", "main"); err != nil {
				return nil, fmt.Errorf("本地项目已创建，Git 初始化失败：%w", err)
			}
			st.HasGitDir = true
			gitStatus = "已初始化"
		}
	}
	generated := "已完成"
	if opts.NoGenerate {
		generated = "已跳过"
	}
	fmt.Fprintf(p.out, "\n%s\n  项目名称：%s\n  项目目录：%s\n  项目类型：%s\n  框架版本：%s\n  MCU 型号：%s\n  默认目标：%s\n  代码生成：%s\n  Git 仓库：%s\n",
		utils.FormatStatus("OK", "项目初始化完成"), m.Project.Name, st.Root, m.Project.Type, m.Forge.Version, m.Project.MCU, m.Targets.Default, generated, gitStatus)
	return files, nil
}

func fetchInitTemplate(out io.Writer, upstream, version string) (string, string, error) {
	if err := doctor.RequireTools(doctor.ToolCategorySync); err != nil {
		return "", "", err
	}
	fmt.Fprintln(out, "正在查询 EGA-Forge 稳定版本...")
	tags, err := listStableTagsWithin(".", upstream, updateGitTimeout)
	if err != nil {
		return "", "", err
	}
	if len(tags) == 0 {
		return "", "", errors.New("上游仓库没有可用的稳定版本标签")
	}
	tag, err := resolveSyncTargetTag(tags, version)
	if err != nil {
		return "", "", err
	}
	if compareVersionTags(tag, versionTag{minor: 5}) < 0 {
		return "", "", errors.New("初始化需要 v0.5.0 或更新的模板")
	}
	fmt.Fprintf(out, "正在获取模板 %s...\n", tag.name)
	stage, err := fetchUpstreamTagToTemp(upstream, tag.name)
	return stage, tag.name, err
}

func generateInitTarget(p initPrompt, m *config.Manifest, adopt, interactive bool) ([]string, error) {
	cfg, err := config.LoadFromManifest(m, m.Targets.Default)
	if err != nil {
		return nil, err
	}
	if !adopt {
		_, err := config.Generate(cfg, true)
		return nil, err
	}
	check, err := config.CheckGenerated(cfg)
	if err != nil {
		return nil, err
	}
	var changed, cleanup []string
	confirm := false
	for _, file := range check.Files {
		if file.Status == "ok" {
			continue
		}
		changed = append(changed, file.Path)
		switch file.Status {
		case "stale":
			cleanup = append(cleanup, file.Path)
			confirm = true
			fmt.Fprintln(p.out, "将删除：", file.Path)
		case "different":
			confirm = true
			fmt.Fprintln(p.out, "将覆盖：", file.Path)
		}
	}
	if confirm {
		if !interactive {
			return nil, errors.New("已有文件需要覆盖或删除，请在交互式终端确认，或使用 --no-generate 跳过生成")
		}
		if err := p.confirm("确认以上文件变更并继续初始化？", false); err != nil {
			return nil, err
		}
		current, err := config.CheckGenerated(cfg)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(current.Files, check.Files) {
			return nil, errors.New("生成文件范围已变化，请重新确认")
		}
	}
	result, err := config.GenerateWithCleanup(cfg, true, cleanup)
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, file := range append(changed, result.Scaffolded...) {
		rel, err := filepath.Rel(m.Root, file)
		if err != nil {
			return nil, err
		}
		files = append(files, filepath.ToSlash(rel))
	}
	return files, nil
}

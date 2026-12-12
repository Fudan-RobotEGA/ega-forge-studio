package commands

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/doctor"
	"egaforge/studio/internal/migrate"
	"egaforge/studio/internal/update"
)

// NewMigrateCommand 创建旧版 EGA-Forge 工程（0.3.x / 0.4.x）迁移命令。
func NewMigrateCommand(settings *utils.Options) *cobra.Command {
	var dryRun bool
	var targetVersion string
	var yes bool
	var force bool
	var noBackup bool
	var runBuild bool

	command := &cobra.Command{
		Use:   "migrate",
		Short: "将旧版 EGA-Forge 工程（0.3.x / 0.4.x）迁移到新版 egaproject.toml 结构并验证",
		Args:  cobra.NoArgs,
		Example: strings.Join([]string{
			"  ega migrate --dry-run",
			"  ega migrate",
			"  ega migrate --to v0.5.0",
			"  ega migrate --build",
		}, "\n"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runMigrate(cmd.OutOrStdout(), settings, migrateCommandOptions{
				DryRun:        dryRun,
				TargetVersion: targetVersion,
				Yes:           yes,
				Force:         force,
				NoBackup:      noBackup,
				Build:         runBuild,
				UpstreamURL:   config.DefaultUpstream,
			})
		},
	}

	command.Flags().BoolVar(&dryRun, "dry-run", false, "仅预览迁移计划，不修改任何文件")
	command.Flags().StringVar(&targetVersion, "to", "", "指定迁移目标版本（默认使用最新稳定版本，需 >= 0.5.0）")
	command.Flags().BoolVar(&yes, "yes", false, "跳过确认提示，适用于自动化")
	command.Flags().BoolVar(&force, "force", false, "忽略本地 Git 未提交修改，强制执行迁移（不推荐）")
	command.Flags().BoolVar(&noBackup, "no-backup", false, "迁移前不自动创建本地 Git 回滚标签")
	command.Flags().BoolVar(&runBuild, "build", false, "迁移并完成诊断后，尝试构建默认目标验证编译")
	return command
}

type migrateCommandOptions struct {
	DryRun        bool
	TargetVersion string
	Yes           bool
	Force         bool
	NoBackup      bool
	Build         bool
	UpstreamURL   string
}

func runMigrate(out io.Writer, settings *utils.Options, opts migrateCommandOptions) error {
	root, err := resolveLegacyProjectRoot(settings)
	if err != nil {
		return err
	}
	if err := doctor.RequireTools(doctor.ToolCategorySync); err != nil {
		return err
	}

	inGitRepo := isGitWorkTree(root)
	if !opts.DryRun && !opts.Force && inGitRepo {
		dirty, dirtyErr := gitDirtyFiles(root)
		if dirtyErr != nil {
			return dirtyErr
		}
		if len(dirty) > 0 {
			preview := dirty
			if len(preview) > 10 {
				preview = append(preview[:10], fmt.Sprintf("... 等共 %d 处变更", len(dirty)))
			}
			return fmt.Errorf(
				"当前 Git 工作区存在未提交修改，已中止迁移：\n  %s\n请先提交或暂存本地修改（以便随时回滚），或加 --force 强制执行。",
				strings.Join(preview, "\n  "),
			)
		}
	}

	url := strings.TrimSpace(opts.UpstreamURL)
	if url == "" {
		url = config.DefaultUpstream
	}
	_, _ = fmt.Fprintf(out, "正在查询上游 EGA-Forge 稳定版本（%s）...\n", url)
	tags, err := listStableTagsWithin(root, url, updateGitTimeout)
	if err != nil {
		return err
	}
	if len(tags) == 0 {
		return fmt.Errorf("上游仓库 %s 没有可用的稳定版本标签。", url)
	}
	targetTag, err := resolveSyncTargetTag(tags, opts.TargetVersion)
	if err != nil {
		return err
	}
	minMigrateVersion := versionTag{major: 0, minor: 5, patch: 0}
	if compareVersionTags(targetTag, minMigrateVersion) < 0 {
		return fmt.Errorf("迁移目标版本 %s 过旧，必须 >= v0.5.0（包含 egaproject.toml 新版结构）。", targetTag.name)
	}

	_, _ = fmt.Fprintf(out, "正在拉取目标版本 %s 以生成迁移计划...\n", targetTag.name)
	stagingDir, err := fetchUpstreamTagToTemp(url, targetTag.name)
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	plan, err := migrate.BuildPlan(root, targetTag.name, stagingDir)
	if err != nil {
		return err
	}
	printMigratePlan(out, plan)

	if opts.DryRun {
		_, _ = fmt.Fprintln(out, "\n以上为迁移预览（--dry-run），未修改任何文件。确认无误后去掉 --dry-run 执行迁移。")
		return nil
	}

	if !opts.Yes {
		confirmed, confirmErr := promptToMigrate(plan)
		if confirmErr != nil {
			return confirmErr
		}
		if !confirmed {
			_, _ = fmt.Fprintln(out, "已取消迁移。")
			return nil
		}
	}

	backupTag := ""
	if inGitRepo && !opts.NoBackup {
		backupTag = createMigrateBackupTag(root, out)
	}

	result, err := migrate.Apply(plan, stagingDir)
	if err != nil {
		if backupTag != "" {
			return fmt.Errorf("迁移失败：%w\n如需回滚到迁移前状态，请运行：git reset --hard %s", err, backupTag)
		}
		return fmt.Errorf("迁移失败：%w", err)
	}

	if strings.Contains(url, "://") || strings.Contains(url, "@") {
		update.Record("", url, tags[len(tags)-1].name)
	}

	_, _ = fmt.Fprintln(out)
	_, _ = fmt.Fprintln(out, utils.FormatStatus("OK", fmt.Sprintf(
		"迁移完成到 %s（清理 %d 项旧路径，更新 %d 个框架文件，未变更 %d 个，改写 %d 个源码文件中的旧 #include）",
		targetTag.name, result.RemovedCount, result.SyncedUpdated, result.SyncedUnchanged, result.RewrittenFiles,
	)))
	if backupTag != "" {
		_, _ = fmt.Fprintf(out, "  回滚点：git reset --hard %s\n", backupTag)
	}
	if result.GenerateWarning != "" {
		_, _ = fmt.Fprintln(out, utils.FormatStatus("WARN", result.GenerateWarning))
	}

	// 自动运行离线工程诊断，验证迁移结果。
	_, _ = fmt.Fprintln(out, "\n正在运行工程诊断验证迁移结果...")
	cliVersion := ""
	if settings != nil {
		cliVersion = settings.CLIVersion
	}
	projectReport := doctor.Inspect(doctor.Options{
		Root:       plan.Root,
		CLIVersion: cliVersion,
		AllTargets: true,
		Required:   true,
	})
	docReport := doctorJSONReport{Project: projectReport}
	docReport.summarize()
	printDoctorHumanReport(out, docReport, false, false)

	if opts.Build {
		_, _ = fmt.Fprintf(out, "\n正在验证默认目标 %s 编译...\n", plan.DefaultTarget)
		if err := buildMigratedDefaultTarget(plan.Root, plan.DefaultTarget, cliVersion); err != nil {
			return fmt.Errorf("迁移已完成，但默认目标 %s 编译验证失败：%w", plan.DefaultTarget, err)
		}
	}
	return nil
}

func resolveLegacyProjectRoot(settings *utils.Options) (string, error) {
	explicit := ""
	if settings != nil {
		explicit = strings.TrimSpace(settings.Root)
	}
	if explicit == "" {
		explicit = strings.TrimSpace(os.Getenv("EGA_ROOT"))
	}
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", fmt.Errorf("无法解析工程路径 %q: %w", explicit, err)
		}
		if _, err := os.Lstat(config.ManifestPath(abs)); err == nil {
			return "", fmt.Errorf("当前工程已存在 %s，无需迁移；如需更新框架文件请运行 ega sync。", config.ManifestFileName)
		}
		if !migrate.IsLegacyProject(abs) {
			return "", fmt.Errorf("目录 %s 不是可识别的旧版 EGA-Forge 工程（需包含 _ega/、CMakeLists.txt 与 config/targets/）。", abs)
		}
		return abs, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if modernRoot, findErr := config.FindProjectRoot(cwd); findErr == nil {
		return "", fmt.Errorf("当前工程（%s）已存在 %s，无需迁移；如需更新框架文件请运行 ega sync。", modernRoot, config.ManifestFileName)
	}
	if legacyRoot, ok := migrate.FindLegacyRoot(cwd); ok {
		return legacyRoot, nil
	}
	return "", errors.New("未检测到旧版 EGA-Forge 工程（需包含 _ega/、CMakeLists.txt 与 config/targets/）；可用 --root 指定目录。")
}

func printMigratePlan(out io.Writer, plan *migrate.Plan) {
	_, _ = fmt.Fprintln(out, "\nEGA Migrate 迁移计划")
	_, _ = fmt.Fprintln(out, doctorSeparator)
	_, _ = fmt.Fprintf(out, "工程路径：%s\n", plan.Root)
	from := plan.LegacyVersion
	if from == "" {
		from = "未知旧版本"
	}
	_, _ = fmt.Fprintf(out, "版本变更：%s → %s\n", from, plan.TargetVersion)
	_, _ = fmt.Fprintf(out, "项目名称：%s (robot)\n", plan.ProjectName)

	_, _ = fmt.Fprintf(out, "\n1. 将生成 %s（默认目标：%s）\n", config.ManifestFileName, plan.DefaultTarget)
	for _, t := range plan.Targets {
		presetInfo := t.Preset
		if t.DebugPreset != "" {
			presetInfo += " / " + t.DebugPreset
		}
		_, _ = fmt.Fprintf(out, "   - %s (%s)：%s → %s（预设：%s）\n", t.Name, t.Variant, t.Config, t.GeneratedDir, presetInfo)
	}
	if len(plan.Renames) > 0 {
		_, _ = fmt.Fprintln(out, "   重命名旧配置文件：")
		for _, r := range plan.Renames {
			_, _ = fmt.Fprintf(out, "   - %s → %s\n", r.From, r.To)
		}
	}

	_, _ = fmt.Fprintln(out, "\n2. 将清理的旧版框架路径")
	if len(plan.RemovePaths) == 0 {
		_, _ = fmt.Fprintln(out, "   （无）")
	} else {
		for _, item := range plan.RemovePaths {
			_, _ = fmt.Fprintf(out, "   - %s\n", item)
		}
	}

	_, _ = fmt.Fprintln(out, "\n3. 将同步的新版框架路径（直接覆盖，不触碰 app/、config/targets/、config/fsm/）")
	for _, item := range plan.ManagedPaths {
		_, _ = fmt.Fprintf(out, "   - %s\n", item)
	}

	_, _ = fmt.Fprintln(out, "\n4. 业务源码中将精确改写的 #include（仅限 _ega/ → _egadapter/）")
	if len(plan.IncludeRewrites) == 0 {
		_, _ = fmt.Fprintln(out, "   （未发现需要改写的 #include）")
	} else {
		for _, rw := range plan.IncludeRewrites {
			_, _ = fmt.Fprintf(out, "   - %s:%d  %s  →  %s\n", rw.Path, rw.Line, rw.Before, rw.After)
		}
	}
	_, _ = fmt.Fprintln(out, doctorSeparator)
}

func promptToMigrate(plan *migrate.Plan) (bool, error) {
	if !stdinIsTTY() || !utils.StdoutIsTTY() {
		return false, errors.New("非交互终端请使用 `ega migrate --yes` 确认迁移。")
	}
	fmt.Printf("确认按上述计划将工程迁移到 %s？[y/N] ", plan.TargetVersion)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return false, nil
	}
	answer := strings.TrimSpace(line)
	return strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"), nil
}

func isGitWorkTree(root string) bool {
	res, err := gitCapture(root, updateGitTimeout, nil, "rev-parse", "--is-inside-work-tree")
	return err == nil && res.code == 0 && strings.TrimSpace(res.stdout) == "true"
}

func gitDirtyFiles(root string) ([]string, error) {
	res, err := gitCapture(root, updateGitTimeout, nil, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	if res.code != 0 {
		return nil, fmt.Errorf("检查 Git 工作区状态失败：%s", strings.TrimSpace(res.stderr))
	}
	var dirty []string
	for _, line := range strings.Split(strings.ReplaceAll(res.stdout, "\r\n", "\n"), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			dirty = append(dirty, trimmed)
		}
	}
	return dirty, nil
}

func createMigrateBackupTag(root string, out io.Writer) string {
	// 确认至少存在一个 HEAD 提交
	head, err := gitCapture(root, updateGitTimeout, nil, "rev-parse", "--verify", "HEAD")
	if err != nil || head.code != 0 {
		_, _ = fmt.Fprintln(out, utils.FormatStatus("WARN", "当前 Git 仓库尚无提交记录，跳过自动创建回滚标签。"))
		return ""
	}
	tag := "pre-migrate-" + time.Now().Format("20060102-150405")
	res, err := gitCapture(root, updateGitTimeout, nil, "tag", tag)
	if err != nil || res.code != 0 {
		_, _ = fmt.Fprintln(out, utils.FormatStatus("WARN", "未能创建自动回滚标签，请确认已手动备份代码。"))
		return ""
	}
	_, _ = fmt.Fprintln(out, utils.FormatStatus("OK", "已创建本地回滚标签："+tag))
	return tag
}

func buildMigratedDefaultTarget(root, targetName, cliVersion string) error {
	if err := doctor.RequireTools(doctor.ToolCategoryBuild); err != nil {
		return err
	}
	manifest, err := config.LoadManifest(root)
	if err != nil {
		return err
	}
	if err := manifest.CheckMinCLIVersion(cliVersion); err != nil {
		return err
	}
	targetCfg, err := manifest.Target(targetName)
	if err != nil {
		return err
	}
	if _, err := resolveCMakePresetBinaryDir(root, targetCfg.Preset); err != nil {
		return err
	}
	configureArgs := []string{
		"--preset", targetCfg.Preset,
		"-DEGA_CONFIG_TARGET=" + targetCfg.Name,
		"-DEGA_FIRMWARE_VARIANT=" + targetCfg.ResolvedVariant(),
		root,
	}
	if err := utils.RunProcess("cmake", configureArgs, root); err != nil {
		return err
	}
	return utils.RunProcess("cmake", []string{"--build", "--preset", targetCfg.Preset}, root)
}

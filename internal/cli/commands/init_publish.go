package commands

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/projectinit"
)

const initGitPushTimeout = 3 * time.Minute

func initGit(root string, args ...string) (string, error) {
	return initGitTimeout(root, updateGitTimeout, nil, args...)
}

func initGitEnv(root string, env []string, args ...string) (string, error) {
	return initGitTimeout(root, updateGitTimeout, env, args...)
}

func initGitTimeout(root string, timeout time.Duration, env []string, args ...string) (string, error) {
	res, err := gitCapture(root, timeout, append(nonInteractiveGitEnv(), env...), args...)
	if err != nil {
		return "", err
	}
	if res.code != 0 {
		return "", errors.New(firstNonEmpty(strings.TrimSpace(res.stderr), "Git 操作失败"))
	}
	return strings.TrimSuffix(strings.TrimSuffix(res.stdout, "\n"), "\r"), nil
}

// githubPushAuthEnv 仅为本次推送的 GitHub HTTPS 仓库设置临时认证头。
func githubPushAuthEnv(token, cloneURL string) []string {
	token = strings.TrimSpace(token)
	cloneURL = strings.TrimSpace(cloneURL)
	repo, ok := projectinit.ParseGitHubRepo(cloneURL)
	if token == "" || !ok || !strings.EqualFold(cloneURL, "https://github.com/"+repo.Owner+"/"+repo.Name+".git") {
		return nil
	}
	count := 0
	if raw := strings.TrimSpace(os.Getenv("GIT_CONFIG_COUNT")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			count = parsed
		}
	}
	// Git 会累加 extraHeader。先在该仓库的作用域内用空值重置，再追加唯一的认证头。
	key := "http." + cloneURL + ".extraHeader"
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
	return []string{
		fmt.Sprintf("GIT_CONFIG_COUNT=%d", count+2),
		fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", count, key),
		fmt.Sprintf("GIT_CONFIG_VALUE_%d=", count),
		fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", count+1, key),
		fmt.Sprintf("GIT_CONFIG_VALUE_%d=AUTHORIZATION: basic %s", count+1, encoded),
	}
}

func checkInitGitRoot(root string) error {
	top, err := initGit(root, "rev-parse", "--show-toplevel")
	if err != nil || !samePath(top, root) {
		return fmt.Errorf("请检查 %s 的 Git 仓库，工作区根目录与项目目录不符", root)
	}
	return nil
}

func publishInit(p initPrompt, st *projectinit.DirStatus, opts initCommandOptions, files []string) error {
	if err := p.confirm("是否将项目发布到 GitHub 私有仓库？", false); err != nil {
		return err
	}
	if !st.HasGitDir {
		return errors.New("请先在本地项目中执行 git init 并暂存要发布的文件，再运行 ega init --publish")
	}
	if err := checkInitGitRoot(st.Root); err != nil {
		return err
	}
	m := st.Manifest
	if err := projectinit.ValidateGitHubRepoName(m.Project.Name); err != nil {
		return fmt.Errorf("%w，请先修改 %s 中的 [project].name", err, config.ManifestFileName)
	}
	remotes, err := initGit(st.Root, "remote")
	if err != nil {
		return err
	}
	rename := false
	if containsRemote(remotes, "origin") {
		origin, err := initGit(st.Root, "remote", "get-url", "origin")
		if err != nil {
			return err
		}
		upstream := m.UpstreamURL()
		if origin != upstream && !projectinit.SameGitHubRepo(origin, upstream) {
			return errors.New("项目已关联其他 origin，已保留现有远端并停止发布")
		}
		if containsRemote(remotes, "upstream") {
			return errors.New("已存在 upstream，请先整理本地 Git 远端")
		}
		rename = true
	}
	plan, err := preparePublish(st, files)
	if err != nil {
		return err
	}
	ctx := context.Background()
	client := opts.githubClient
	if client == nil {
		auth := projectinit.DetectGitHubAuth(ctx, st.Root)
		if auth == nil {
			return errors.New("请先登录 GitHub，再运行 ega init --publish")
		}
		client = projectinit.NewGitHubClient(auth.Token)
	}
	login, owner, err := selectInitOwner(ctx, p, client, opts.Owner)
	if err != nil {
		return err
	}
	if plan.changes != "" {
		fmt.Fprintln(p.out, publishChangePreview(plan.changes))
	} else if plan.commit {
		fmt.Fprintln(p.out, "将提交本次初始化创建的项目文件。")
	}
	fmt.Fprintf(p.out, "\n请确认发布信息：\n  仓库：%s/%s（私有）\n  本地目录：%s\n  分支：%s\n  发布内容：%s 个文件，包含当前分支全部历史（已有 %s 个提交）\n", owner, m.Project.Name, st.Root, plan.branch, plan.count, plan.commits)
	if rename {
		fmt.Fprintln(p.out, "  原模板 origin 将保留为 upstream。")
	}
	fmt.Fprintln(p.out, "  其他未提交的工作区文件不会上传。")
	if err := p.confirm("确认创建私有仓库并推送项目代码？", false); err != nil {
		return err
	}
	head, err := plan.finalize(st.Root)
	if err != nil {
		return err
	}
	created, err := client.CreatePrivateRepo(ctx, login, owner, m.Project.Name, m.Project.Description)
	if err != nil {
		return fmt.Errorf("已保留本地项目，创建远端仓库失败：%w", err)
	}
	if rename {
		if _, err := initGit(st.Root, "remote", "rename", "origin", "upstream"); err != nil {
			return fmt.Errorf("已创建 %s，保留模板远端失败：%w", created.HTMLURL, err)
		}
	}
	if _, err := initGit(st.Root, "remote", "add", "origin", created.CloneURL); err != nil {
		if rename {
			_, _ = initGit(st.Root, "remote", "rename", "upstream", "origin")
		}
		return fmt.Errorf("已创建 %s，关联 origin 失败：%w", created.HTMLURL, err)
	}
	// 使用已确认的提交 ID，避免网络请求期间分支前移导致额外内容被推送。
	pushEnv := githubPushAuthEnv(client.Token, created.CloneURL)
	if _, err := initGitTimeout(st.Root, initGitPushTimeout, pushEnv, "push", "--no-follow-tags", "origin", head+":refs/heads/"+plan.branch); err != nil {
		return fmt.Errorf("已创建 %s 并保留本地提交，推送失败，请检查 Git 凭据后执行 git push -u origin HEAD：%w", created.HTMLURL, err)
	}
	if _, err := initGit(st.Root, "branch", "--set-upstream-to=origin/"+plan.branch, "--", plan.branch); err != nil {
		fmt.Fprintln(p.out, utils.FormatStatus("WARN", "已完成推送，请手动配置分支跟踪关系："+err.Error()))
	}
	fmt.Fprintf(p.out, "%s\n  远端仓库：%s（私有）\n  分支：%s\n", utils.FormatStatus("OK", "项目发布完成"), created.HTMLURL, plan.branch)
	return nil
}

func publishChangePreview(changes string) string {
	const limit = 8
	lines := strings.SplitN(changes, "\n", limit+1)
	if len(lines) <= limit {
		return "待提交变更：\n" + changes
	}
	total := strings.Count(changes, "\n") + 1
	return fmt.Sprintf("待提交变更（共 %d 个文件，仅显示前 %d 个）：\n%s", total, limit, strings.Join(lines[:limit], "\n"))
}

func containsRemote(remotes, name string) bool {
	return strings.Contains("\n"+remotes+"\n", "\n"+name+"\n")
}

func selectInitOwner(ctx context.Context, p initPrompt, client *projectinit.GitHubClient, owner string) (string, string, error) {
	upstream, _ := projectinit.ParseGitHubRepo(config.DefaultUpstream)
	owner = strings.TrimSpace(owner)
	access, err := client.CheckOrgAccess(ctx, firstNonEmpty(owner, upstream.Owner))
	if err != nil {
		return "", "", err
	}
	if access.Login == "" {
		return "", "", errors.New("GitHub 登录已失效，请重新登录")
	}
	if owner == "" {
		fmt.Fprintf(p.out, "当前 GitHub 账号：%s\n  [1] 战队组织：%s\n  [2] 个人账号：%s\n", access.Login, upstream.Owner, access.Login)
		if !access.Authorized {
			fmt.Fprintf(p.out, "组织暂不可用：%s。可输入 2 选择个人账号。\n", access.Reason)
		}
		for owner == "" {
			choice, err := p.text("请选择仓库归属，输入序号", "1")
			if err != nil {
				return "", "", err
			}
			switch choice {
			case "1":
				owner = upstream.Owner
			case "2":
				owner = access.Login
			default:
				fmt.Fprintln(p.out, "请输入 1 或 2。")
			}
		}
	}
	if !strings.EqualFold(owner, access.Login) && !access.Authorized {
		return "", "", fmt.Errorf("无法确认组织 %s 的成员身份：%s", owner, access.Reason)
	}
	return access.Login, owner, nil
}

type publishPlan struct {
	branch, head, index, tree string
	count, commits, changes   string
	commit                    bool
}

func publishState(root string) (publishPlan, error) {
	var plan publishPlan
	var err error
	plan.branch, err = initGit(root, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return plan, errors.New("请先切换到要发布的本地分支")
	}
	plan.index, err = initGit(root, "write-tree")
	if err != nil {
		return plan, err
	}
	plan.head, err = initGit(root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		if ref, refErr := initGit(root, "for-each-ref", "--format=%(refname)", "refs/heads/"+plan.branch); refErr != nil || ref != "" {
			return plan, err
		}
		plan.commits = "0"
	} else {
		plan.commits, err = initGit(root, "rev-list", "--count", "HEAD")
		if err != nil {
			return plan, err
		}
	}
	return plan, nil
}

// preparePublish 用临时索引预览新项目；已有业务项目只发布提交历史及用户明确暂存的内容。
func preparePublish(st *projectinit.DirStatus, files []string) (publishPlan, error) {
	root := st.Root
	plan, err := publishState(root)
	if err != nil {
		return plan, err
	}
	plan.tree = plan.index
	if st.Mode != projectinit.ModeRobot {
		if st.Mode == projectinit.ModeAdopt && plan.head == "" {
			return plan, errors.New("模板没有提交历史，请先用 git add 暂存要发布的项目文件，再运行 ega init --publish")
		}
		staged, err := initGit(root, "diff", "--cached", "--name-only")
		if err != nil || staged != "" {
			return plan, errors.New("已有暂存变更，请先检查暂存区，再运行 ega init --publish")
		}
		plan.tree, err = stageInitFiles(root, plan.head, files)
		if err != nil {
			return plan, err
		}
	}
	manifest, err := initGit(root, "show", plan.tree+":"+config.ManifestFileName)
	if err != nil {
		return plan, errors.New("请用 git add 暂存要发布的项目文件（含 egaproject.toml），再运行 ega init --publish")
	}
	m, err := config.ParseManifest([]byte(manifest), config.ManifestFileName)
	if err != nil || m.Project.Type != config.ProjectTypeRobot || m.Project.Name != st.Manifest.Project.Name {
		return plan, errors.New("待发布的清单与本地项目不符，请先确认并暂存 egaproject.toml")
	}
	paths, err := initGit(root, "ls-tree", "-r", "-z", "--name-only", plan.tree)
	if err != nil {
		return plan, err
	}
	plan.count = fmt.Sprint(strings.Count(paths, "\x00"))
	plan.commit = true
	if plan.head != "" {
		plan.changes, err = initGit(root, "diff", "--name-status", plan.head, plan.tree)
		plan.commit = plan.changes != ""
	} else if st.Mode == projectinit.ModeRobot {
		plan.changes, err = initGit(root, "ls-tree", "-r", "--name-only", plan.tree)
	}
	return plan, err
}

func stageInitFiles(root, head string, files []string) (string, error) {
	dir, err := os.MkdirTemp("", "ega-publish-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	if head != "" {
		if _, err := initGitEnv(root, env, "read-tree", head); err != nil {
			return "", err
		}
	}
	// 仅暂存初始化清单中的路径，并尊重 .gitignore。
	listed, err := initGitEnv(root, env, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	allowed := make(map[string]bool)
	for _, path := range strings.Split(listed, "\x00") {
		allowed[path] = true
	}
	var paths strings.Builder
	for _, path := range files {
		if allowed[path] {
			paths.WriteString(path)
			paths.WriteByte(0)
		}
	}
	list := filepath.Join(dir, "paths")
	if err := os.WriteFile(list, []byte(paths.String()), 0o600); err != nil {
		return "", err
	}
	if _, err := initGitEnv(root, env, "--literal-pathspecs", "add", "--pathspec-from-file="+list, "--pathspec-file-nul"); err != nil {
		return "", err
	}
	return initGitEnv(root, env, "write-tree")
}

func (plan publishPlan) finalize(root string) (string, error) {
	current, err := publishState(root)
	if err != nil || current.index != plan.index || current.head != plan.head || current.branch != plan.branch {
		return "", errors.New("分支或暂存区已发生变化，请重新确认发布内容")
	}
	if !plan.commit {
		return plan.head, nil
	}
	if plan.index != plan.tree {
		if _, err := initGit(root, "read-tree", plan.tree); err != nil {
			return "", err
		}
	}
	if _, err := initGit(root, "commit", "-m", "chore: initialize EGA-Forge robot project"); err != nil {
		return "", fmt.Errorf("本地提交失败，请检查 Git 配置与暂存区：%w", err)
	}
	head, err := initGit(root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	tree, err := initGit(root, "rev-parse", head+"^{tree}")
	if err != nil || tree != plan.tree {
		return "", errors.New("本地提交内容与确认时不符，已停止发布")
	}
	return head, nil
}

package commands

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"egaforge/studio/internal/cli/utils"
	"egaforge/studio/internal/config"
	"egaforge/studio/internal/projectinit"
)

func initProjectFixture(t *testing.T, kind string) string {
	t.Helper()
	root := t.TempDir()
	writeTestFile(t, root, config.ManifestFileName, manifestWithUpstream(kind, "0.5.0", config.DefaultUpstream, nil))
	for _, name := range []string{"README.md", "_cmake/a", "_egadapter/a", "app/main.cpp", "CMakeLists.txt", "CMakePresets.json", "scripts/test.py", "AGENTS.md", "doc/a"} {
		writeTestFile(t, root, name, "test")
	}
	writeTestFile(t, root, "config/targets/robot.yaml", "schema_version: 1\n")
	return root
}

func initTemplateFixture(t *testing.T) string {
	t.Helper()
	initSyncTestGitEnv(t)
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	root := initProjectFixture(t, "forge")
	gitIn(t, root, "init")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-m", "template")
	gitIn(t, root, "tag", "v0.5.0")
	return root
}

func testInit(t *testing.T, input string, opts initCommandOptions) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := runInit(&out, strings.NewReader(input), &utils.Options{CLIVersion: "0.6.5"}, opts)
	return out.String(), err
}

func TestInitLocalTemplate(t *testing.T) {
	src := initTemplateFixture(t)
	base := t.TempDir()
	t.Chdir(base)
	rel, err := filepath.Rel(base, src)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "infantry")
	out, err := testInit(t, "\n\n", initCommandOptions{TargetDir: target, Upstream: rel, interactive: true})
	if err != nil {
		t.Fatal(out, err)
	}
	for _, hint := range []string{"项目名称推荐格式：RM20xx_xxx", "RM2027_Infantry_Chassis", "赛季序号", "兵种", "按回车默认：infantry", "建议 20 字以上", "按回车默认：留空"} {
		if !strings.Contains(out, hint) {
			t.Fatalf("缺少提示 %q：%s", hint, out)
		}
	}
	if strings.Contains(out, "下一步") || strings.Contains(out, "GitHub") {
		t.Fatal(out)
	}
	m, err := config.LoadManifest(target)
	if err != nil || m.Project.Name != "infantry" || m.Project.Type != "robot" || m.Forge.Upstream != src {
		t.Fatal(m, err)
	}
	for _, name := range []string{"app/generated/can_config.hpp", "scripts/test.py", "README.md", ".git"} {
		if _, err := os.Stat(filepath.Join(target, name)); err != nil {
			t.Fatal(err)
		}
	}
	if gitIn(t, target, "remote") != "" || gitIn(t, target, "ls-files") != "" || gitIn(t, target, "rev-list", "--all") != "" {
		t.Fatal("本地初始化应保留空 Git 仓库")
	}
	before := readTestFile(t, target, config.ManifestFileName)
	out, err = testInit(t, "", initCommandOptions{TargetDir: target, Name: "wrong", Yes: true})
	if err != nil || !strings.Contains(out, "无需重复初始化") || readTestFile(t, target, config.ManifestFileName) != before {
		t.Fatal(out, err)
	}
}

func TestInitRejectBeforePrompt(t *testing.T) {
	initSyncTestGitEnv(t)
	ordinary := t.TempDir()
	writeTestFile(t, ordinary, "app/generated/notes.txt", "personal")
	project := initProjectFixture(t, "robot")
	broken := initProjectFixture(t, "forge")
	if err := os.Remove(filepath.Join(broken, "CMakeLists.txt")); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	gitIn(t, empty, "init")
	gitIn(t, empty, "commit", "--allow-empty", "-m", "history")
	staged := t.TempDir()
	gitIn(t, staged, "init")
	writeTestFile(t, staged, "local", "test")
	gitIn(t, staged, "add", "local")
	if err := os.Remove(filepath.Join(staged, "local")); err != nil {
		t.Fatal(err)
	}
	fake := t.TempDir()
	if err := os.Mkdir(filepath.Join(fake, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{ordinary, filepath.Join(project, "new", "sub"), broken, empty, staged, fake} {
		for _, yes := range []bool{true, false} {
			out, err := testInit(t, "", initCommandOptions{TargetDir: dir, interactive: true, Yes: yes, Upstream: filepath.Join(t.TempDir(), "missing")})
			if err == nil || out != "" {
				t.Fatalf("应在提示或联网前拒绝 %s: %s %v", dir, out, err)
			}
		}
	}
	if readTestFile(t, ordinary, "app/generated/notes.txt") != "personal" {
		t.Fatal("误删文件")
	}
}

func TestInitEmptyGit(t *testing.T) {
	src := initTemplateFixture(t)
	target := t.TempDir()
	gitIn(t, target, "init")
	gitIn(t, target, "remote", "add", "origin", "local-business")
	out, err := testInit(t, "", initCommandOptions{TargetDir: target, Upstream: src, Yes: true})
	if err != nil || gitIn(t, target, "remote", "get-url", "origin") != "local-business" {
		t.Fatal(out, err)
	}
}

func TestInitValidateBeforeWrite(t *testing.T) {
	src := initTemplateFixture(t)
	writeTestFile(t, src, config.ManifestFileName, strings.ReplaceAll(readTestFile(t, src, config.ManifestFileName), `min_cli = "0.4.0"`, `min_cli = "99.0.0"`))
	gitIn(t, src, "commit", "-am", "raise min_cli")
	gitIn(t, src, "tag", "v0.6.0")
	before := readTestFile(t, src, config.ManifestFileName)
	for _, dir := range []string{src, filepath.Join(t.TempDir(), "new")} {
		out, err := testInit(t, "", initCommandOptions{TargetDir: dir, Upstream: src, Yes: true, NoGenerate: true})
		if err == nil || !strings.Contains(err.Error(), "min_cli") {
			t.Fatal(out, err)
		}
		if dir != src {
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("残留目标目录")
			}
		}
	}
	if readTestFile(t, src, config.ManifestFileName) != before {
		t.Fatal("提前改写清单")
	}
}

func TestInitAdoptConfirm(t *testing.T) {
	root := initProjectFixture(t, "forge")
	before := readTestFile(t, root, config.ManifestFileName)
	writeTestFile(t, root, "app/generated/notes.txt", "personal")
	opts := initCommandOptions{TargetDir: root, interactive: true, NoGit: true, Name: "bot", Description: "robot"}
	for _, input := range []string{"", "wrong\nn\n", "\n\n"} {
		out, err := testInit(t, input, opts)
		if err != nil || !strings.Contains(out, "已取消") || readTestFile(t, root, config.ManifestFileName) != before {
			t.Fatal(out, err)
		}
	}
	opts.interactive = false
	opts.Yes = true
	if _, err := testInit(t, "", opts); err == nil {
		t.Fatal("--yes 不应跳过删除确认")
	}
	opts.Version = "v0.6.0"
	opts.NoGenerate = true
	if _, err := testInit(t, "", opts); err == nil {
		t.Fatal("版本不符应拒绝")
	}
	opts.Version = "v0.5.0"
	out, err := testInit(t, "", opts)
	if err != nil || readTestFile(t, root, "app/generated/notes.txt") != "personal" {
		t.Fatal(out, err)
	}
}

func TestInitAdoptPublishFailure(t *testing.T) {
	root := initTemplateFixture(t)
	gitIn(t, root, "remote", "add", "origin", config.DefaultUpstream)
	writeTestFile(t, root, "private.txt", "personal")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			_, _ = w.Write([]byte(`{"login":"dev"}`))
		case "/user/repos":
			http.Error(w, `{"message":"creation denied"}`, http.StatusForbidden)
		default:
			t.Errorf("意外请求：%s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	opts := initCommandOptions{TargetDir: root, Name: "HeroBot", Owner: "dev", Publish: true, Yes: true, interactive: true,
		githubClient: &projectinit.GitHubClient{BaseURL: srv.URL, HTTPClient: srv.Client()}}
	out, err := testInit(t, "y\ny\n", opts)
	if err == nil || !strings.Contains(err.Error(), "creation denied") || !strings.Contains(out, "项目初始化完成") {
		t.Fatal(out, err)
	}
	m, err := config.LoadManifest(root)
	if err != nil || m.Project.Type != "robot" || gitIn(t, root, "remote", "get-url", "origin") != config.DefaultUpstream || gitIn(t, root, "ls-files", "private.txt") != "" {
		t.Fatal("发布失败后项目、模板远端或无关文件发生异常", err)
	}
}

func TestInitFlags(t *testing.T) {
	cmd := NewInitCommand(&utils.Options{})
	for _, name := range []string{"force", "no-remote", "public", "private"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Fatal(name)
		}
	}
	if cmd.Flags().Lookup("publish") == nil {
		t.Fatal("缺少 --publish")
	}
	for _, opts := range []initCommandOptions{{Publish: true, Yes: true}, {Owner: "team"}, {Publish: true, NoGit: true, interactive: true}} {
		opts.TargetDir = t.TempDir()
		if out, err := testInit(t, "", opts); err == nil || out != "" {
			t.Fatal(out, err)
		}
	}
}

func initMockGitHub(t *testing.T, calls, posts *atomic.Int32) *projectinit.GitHubClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/user":
			_, _ = w.Write([]byte(`{"login":"dev"}`))
		case "/user/memberships/orgs/Fudan-RobotEGA":
			_, _ = w.Write([]byte(`{"state":"active"}`))
		case "/orgs/Fudan-RobotEGA/repos":
			posts.Add(1)
			w.WriteHeader(201)
			_, _ = w.Write([]byte(`{"private":true,"full_name":"Fudan-RobotEGA/HeroBot","html_url":"https://github.com/Fudan-RobotEGA/HeroBot","clone_url":"https://github.com/Fudan-RobotEGA/HeroBot.git"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &projectinit.GitHubClient{BaseURL: srv.URL, HTTPClient: srv.Client()}
}

func TestPublishChangePreview(t *testing.T) {
	eight := "M\ta.cpp\nA\tb.cpp\nD\tc.cpp\nM\td.cpp\nM\te.cpp\nM\tf.cpp\nM\tg.cpp\nM\th.cpp"
	if got := publishChangePreview(eight); !strings.HasSuffix(got, eight) || strings.Contains(got, "仅显示") {
		t.Fatal(got)
	}
	got := publishChangePreview(eight + "\nM\ti.cpp")
	if !strings.Contains(got, "共 9 个文件，仅显示前 8 个") || !strings.HasSuffix(got, eight) {
		t.Fatal(got)
	}
}

func TestInitPublishConfirmationAndHistory(t *testing.T) {
	root := initTemplateFixture(t)
	gitIn(t, root, "remote", "add", "origin", config.DefaultUpstream)
	writeTestFile(t, root, "private.txt", "local only")
	var calls, posts atomic.Int32
	opts := initCommandOptions{TargetDir: root, Yes: true, Name: "HeroBot", interactive: true, githubClient: initMockGitHub(t, &calls, &posts), NoGenerate: true}
	out, err := testInit(t, "", opts)
	if err != nil || calls.Load() != 0 || gitIn(t, root, "remote", "get-url", "origin") != config.DefaultUpstream {
		t.Fatal(out, err)
	}
	gitIn(t, root, "add", config.ManifestFileName)
	opts.Publish = true
	for _, input := range []string{"", "\n", "bad\nn\n", "y\n\n\n", "y\n\nyes"} {
		out, err = testInit(t, input, opts)
		if err != nil || posts.Load() != 0 || !strings.Contains(out, "取消发布") {
			t.Fatal(out, err)
		}
		if !strings.HasPrefix(input, "y") && calls.Load() != 0 {
			t.Fatal("首次确认前访问了 GitHub")
		}
	}
	if calls.Load() == 0 || gitIn(t, root, "rev-list", "--count", "HEAD") != "1" {
		t.Fatal("二次确认前不应提交")
	}
	remote := t.TempDir()
	gitIn(t, remote, "init", "--bare")
	gitIn(t, root, "config", "url."+filepath.ToSlash(remote)+".insteadOf", "https://github.com/Fudan-RobotEGA/HeroBot.git")
	out, err = testInit(t, "yes\n\ny\n", opts)
	if err != nil || posts.Load() != 1 || !strings.Contains(out, "项目发布完成") {
		t.Fatal(out, err)
	}
	preview := strings.Index(out, "待提交变更")
	summary := strings.Index(out, "仓库：Fudan-RobotEGA/HeroBot（私有）")
	if preview < 0 || summary <= preview || strings.Index(out, "确认创建私有仓库") <= summary {
		t.Fatal(out)
	}
	if gitIn(t, root, "remote", "get-url", "upstream") != config.DefaultUpstream || gitIn(t, remote, "rev-list", "--count", "main") != "2" || gitIn(t, remote, "ls-tree", "--name-only", "main", "private.txt") != "" {
		t.Fatal("历史、上游或推送范围错误")
	}
}

func TestInitNewPublish(t *testing.T) {
	src := initTemplateFixture(t)
	var calls, posts atomic.Int32
	remote := t.TempDir()
	gitIn(t, remote, "init", "--bare")
	gitIn(t, src, "config", "--global", "url."+filepath.ToSlash(remote)+".insteadOf", "https://github.com/Fudan-RobotEGA/HeroBot.git")
	opts := initCommandOptions{TargetDir: filepath.Join(t.TempDir(), "HeroBot"), Upstream: src, Publish: true, Yes: true, interactive: true, githubClient: initMockGitHub(t, &calls, &posts)}
	out, err := testInit(t, "y\n1\ny\n", opts)
	if err != nil || posts.Load() != 1 || gitIn(t, remote, "ls-tree", "--name-only", "main", config.ManifestFileName) == "" {
		t.Fatal(out, err)
	}
	if gitIn(t, remote, "ls-tree", "--name-only", "main", "AGENTS.md") != "" {
		t.Fatal("不应包含模板专属文件")
	}
}

func TestInitPublishRejectsInvalidRepoName(t *testing.T) {
	root := initTemplateFixture(t)
	var calls, posts atomic.Int32
	opts := initCommandOptions{
		TargetDir:    root,
		Name:         "my robot",
		Yes:          true,
		Publish:      true,
		NoGenerate:   true,
		interactive:  true,
		githubClient: initMockGitHub(t, &calls, &posts),
	}
	out, err := testInit(t, "y\n", opts)
	if err == nil || !strings.Contains(err.Error(), "GitHub 不支持的字符") {
		t.Fatalf("应拒绝非法仓库名: out=%s err=%v", out, err)
	}
	if calls.Load() != 0 || posts.Load() != 0 {
		t.Fatalf("拒绝非法仓库名前不应访问 GitHub: calls=%d posts=%d", calls.Load(), posts.Load())
	}
	if gitIn(t, root, "rev-list", "--count", "HEAD") != "1" {
		t.Fatal("拒绝非法仓库名前不应创建本地提交")
	}
}

func TestGitHubPushAuthEnv(t *testing.T) {
	if env := githubPushAuthEnv("", "https://github.com/org/repo.git"); env != nil {
		t.Fatalf("空 token 不应注入认证头: %v", env)
	}
	if env := githubPushAuthEnv("tok", "https://example.com/org/repo.git"); env != nil {
		t.Fatalf("非 github.com 地址不应注入认证头: %v", env)
	}
	for _, url := range []string{"https://github.com/", "https://github.com/org/", "git@github.com:org/repo.git"} {
		if githubPushAuthEnv("tok", url) != nil {
			t.Fatalf("不应为 %s 设置认证头", url)
		}
	}
}

func TestGitHubPushAuthReplacesInheritedHeaders(t *testing.T) {
	initSyncTestGitEnv(t)
	t.Setenv("GIT_ALLOW_PROTOCOL", "http")
	t.Setenv("NO_PROXY", "127.0.0.1")
	root := t.TempDir()
	gitIn(t, root, "init")
	const target = "/org/repo.git"
	const other = "/org/other.git"
	fresh := "basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:test-token"))
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/info/refs") {
			requests.Add(1)
			want := "basic host-default"
			if r.URL.Path == target+"/info/refs" {
				want = fresh
			}
			if got := r.Header.Values("Authorization"); len(got) != 1 || got[0] != want {
				t.Errorf("%s 认证头重复或未按仓库隔离：%v", r.URL.Path, got)
			}
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "http."+srv.URL+"/.extraHeader")
	t.Setenv("GIT_CONFIG_VALUE_0", "Authorization: basic host-default")
	t.Setenv("GIT_CONFIG_KEY_1", "http."+srv.URL+target+".extraHeader")
	t.Setenv("GIT_CONFIG_VALUE_1", "Authorization: basic stale")
	// 仅替换测试配置里的协议和主机，让 Git 在本地执行真实的 URL 匹配与请求头合并。
	env := githubPushAuthEnv("test-token", "https://github.com"+target)
	for i := range env {
		env[i] = strings.Replace(env[i], "https://github.com", srv.URL, 1)
	}
	for _, path := range []string{target, other} {
		// 服务端收到请求后即返回 404，无需提供真实仓库。
		_, _ = initGitEnv(root, env, "ls-remote", srv.URL+path)
	}
	if requests.Load() != 2 {
		t.Fatalf("预期 Git 分别访问两个仓库，实际收到 %d 次请求", requests.Load())
	}
}

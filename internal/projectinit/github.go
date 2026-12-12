package projectinit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	// DefaultGitHubAPIBase 是 GitHub REST API 的默认地址。
	DefaultGitHubAPIBase = "https://api.github.com"

	githubCommandTimeout = 5 * time.Second
	githubHTTPTimeout    = 20 * time.Second
)

// GitHubRepo 描述一个 GitHub 仓库的坐标。
type GitHubRepo struct {
	Host  string
	Owner string
	Name  string
}

// ParseGitHubRepo 从 HTTPS 或 SSH 地址解析 GitHub 仓库坐标。
func ParseGitHubRepo(raw string) (GitHubRepo, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return GitHubRepo{}, false
	}

	var host, repoPath string
	if strings.HasPrefix(trimmed, "git@") {
		rest := strings.TrimPrefix(trimmed, "git@")
		colon := strings.IndexByte(rest, ':')
		if colon <= 0 {
			return GitHubRepo{}, false
		}
		host = rest[:colon]
		repoPath = rest[colon+1:]
	} else if strings.Contains(trimmed, "://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return GitHubRepo{}, false
		}
		host = parsed.Hostname()
		repoPath = parsed.Path
	} else {
		return GitHubRepo{}, false
	}

	if !strings.EqualFold(host, "github.com") {
		return GitHubRepo{}, false
	}
	repoPath = strings.Trim(strings.TrimSpace(repoPath), "/")
	repoPath = strings.TrimSuffix(repoPath, ".git")
	parts := strings.Split(repoPath, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return GitHubRepo{}, false
	}
	return GitHubRepo{
		Host:  "github.com",
		Owner: parts[0],
		Name:  parts[1],
	}, true
}

// SameGitHubRepo 判断两个仓库地址是否指向同一个 GitHub 仓库。
func SameGitHubRepo(left, right string) bool {
	a, okA := ParseGitHubRepo(left)
	b, okB := ParseGitHubRepo(right)
	if !okA || !okB {
		return false
	}
	return strings.EqualFold(a.Host, b.Host) &&
		strings.EqualFold(a.Owner, b.Owner) &&
		strings.EqualFold(a.Name, b.Name)
}

// GitHubAuth 保存静默探测到的本机 GitHub 认证凭据。
type GitHubAuth struct {
	Token  string
	Source string // "gh"、"env" 或 "git-credential"
}

// DetectGitHubAuth 按优先级静默探测本机可用的 GitHub Token（绝不触发交互弹窗）。
func DetectGitHubAuth(ctx context.Context, dir string) *GitHubAuth {
	if token := probeGHAuthToken(ctx, dir); token != "" {
		return &GitHubAuth{Token: token, Source: "gh"}
	}
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if token := strings.TrimSpace(os.Getenv(key)); token != "" {
			return &GitHubAuth{Token: token, Source: "env"}
		}
	}
	if token := probeGitCredentialToken(ctx, dir); token != "" {
		return &GitHubAuth{Token: token, Source: "git-credential"}
	}
	return nil
}

func probeGHAuthToken(parent context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(parent, githubCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return ""
	}
	return strings.TrimSpace(stdout.String())
}

func probeGitCredentialToken(parent context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(parent, githubCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "credential", "fill")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\n\n")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return ""
	}
	for _, line := range strings.Split(strings.ReplaceAll(stdout.String(), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "password=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "password="))
		}
	}
	return ""
}

// GitHubClient 封装 GitHub 身份、组织成员检查和私有仓库创建。
type GitHubClient struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

// NewGitHubClient 创建指向官方 GitHub API 的客户端。
func NewGitHubClient(token string) *GitHubClient {
	return &GitHubClient{
		BaseURL:    DefaultGitHubAPIBase,
		Token:      strings.TrimSpace(token),
		HTTPClient: &http.Client{Timeout: githubHTTPTimeout},
	}
}

func (c *GitHubClient) baseURL() string {
	base := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	if base == "" {
		return DefaultGitHubAPIBase
	}
	return base
}

func (c *GitHubClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: githubHTTPTimeout}
}

// OrgAccess 描述当前 GitHub 账号对目标组织的访问与成员状态。
type OrgAccess struct {
	Login      string
	Org        string
	Authorized bool
	Reason     string
}

// CheckUser 校验当前 Token 是否有效并返回登录用户名。
func (c *GitHubClient) CheckUser(ctx context.Context) (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	status, body, err := c.doJSON(ctx, http.MethodGet, "/user", nil, &user)
	if err != nil {
		return "", err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return "", nil
	}
	if status < 200 || status >= 300 {
		return "", fmt.Errorf("校验 GitHub 登录身份失败（HTTP %d）：%s", status, extractGitHubErrorMessage(body))
	}
	return strings.TrimSpace(user.Login), nil
}

// CheckOrgAccess 校验当前 Token 是否有效，以及账号是否属于目标组织（active 成员）。
func (c *GitHubClient) CheckOrgAccess(ctx context.Context, org string) (*OrgAccess, error) {
	org = strings.TrimSpace(org)
	if org == "" {
		return nil, errors.New("未指定目标 GitHub 组织名称")
	}

	login, err := c.CheckUser(ctx)
	if err != nil {
		return nil, err
	}
	if login == "" {
		return &OrgAccess{
			Org:        org,
			Authorized: false,
			Reason:     "当前 GitHub 凭据无效或权限不足",
		}, nil
	}

	if strings.EqualFold(login, org) {
		return &OrgAccess{Login: login, Authorized: true}, nil
	}
	var membership struct {
		State string `json:"state"`
	}
	memPath := fmt.Sprintf("/user/memberships/orgs/%s", url.PathEscape(org))
	status, body, err := c.doJSON(ctx, http.MethodGet, memPath, nil, &membership)
	if err != nil {
		return nil, err
	}
	switch {
	case status >= 200 && status < 300:
		if strings.EqualFold(membership.State, "active") {
			return &OrgAccess{
				Login:      login,
				Org:        org,
				Authorized: true,
			}, nil
		}
		return &OrgAccess{
			Login:      login,
			Org:        org,
			Authorized: false,
			Reason:     fmt.Sprintf("账号 %s 在组织 %s 中的成员状态为 %q（需先接受邀请）", login, org, membership.State),
		}, nil
	case status == http.StatusNotFound:
		return &OrgAccess{
			Login:      login,
			Org:        org,
			Authorized: false,
			Reason:     fmt.Sprintf("账号 %s 不是组织 %s 的成员，或无权访问该组织", login, org),
		}, nil
	case status == http.StatusForbidden:
		return &OrgAccess{
			Login:      login,
			Org:        org,
			Authorized: false,
			Reason:     fmt.Sprintf("账号 %s 缺少访问组织 %s 的权限：%s", login, org, extractGitHubErrorMessage(body)),
		}, nil
	default:
		return nil, fmt.Errorf("检查组织 %s 权限失败（HTTP %d）：%s", org, status, extractGitHubErrorMessage(body))
	}
}

// CreatedRepo 描述成功创建的下游仓库信息。
type CreatedRepo struct {
	FullName string `json:"full_name"`
	HTMLURL  string `json:"html_url"`
	CloneURL string `json:"clone_url"`
	SSHURL   string `json:"ssh_url"`
	Private  bool   `json:"private"`
}

// ValidateGitHubRepoName 校验仓库名是否符合 GitHub 命名规则，
// 避免 GitHub 在建仓时自动改写名称导致归属校验失败并残留空仓库。
func ValidateGitHubRepoName(name string) error {
	if name == "" || len(name) > 100 {
		return errors.New("仓库名称长度须在 1 到 100 个字符之间")
	}
	if name == "." || name == ".." || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return fmt.Errorf("仓库名称 %q 不能为 . / .. 或以 . 开头/结尾", name)
	}
	if strings.HasSuffix(strings.ToLower(name), ".git") {
		return fmt.Errorf("仓库名称 %q 不能以 .git 结尾", name)
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		valid := (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' || ch == '.'
		if !valid {
			return fmt.Errorf("仓库名称 %q 包含 GitHub 不支持的字符（仅支持英文字母、数字、-、_、.）", name)
		}
	}
	return nil
}

// CreatePrivateRepo 创建无初始提交的私有仓库，保留本地项目的版本和提交历史。
func (c *GitHubClient) CreatePrivateRepo(ctx context.Context, login, owner, name, description string) (*CreatedRepo, error) {
	if login == "" || owner == "" || name == "" {
		return nil, errors.New("请确认 GitHub 账号、仓库归属和名称")
	}
	if err := ValidateGitHubRepoName(name); err != nil {
		return nil, err
	}
	endpoint := "/user/repos"
	if !strings.EqualFold(owner, login) {
		endpoint = "/orgs/" + url.PathEscape(owner) + "/repos"
	}
	payload := map[string]any{"name": name, "description": description, "private": true, "auto_init": false}
	var created CreatedRepo
	status, body, err := c.doJSON(ctx, http.MethodPost, endpoint, payload, &created)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		msg := extractGitHubErrorMessage(body)
		switch status {
		case http.StatusForbidden:
			return nil, fmt.Errorf("在 %s 下创建私有仓库 %s 权限不足（请确认账号拥有建仓权限且 Token 含 repo 权限）：%s", owner, name, msg)
		case http.StatusNotFound:
			return nil, fmt.Errorf("请检查 %s 的仓库创建权限：%s", owner, msg)
		case http.StatusUnprocessableEntity:
			return nil, fmt.Errorf("创建私有仓库 %s/%s 失败（仓库可能已存在或名称不合法）：%s", owner, name, msg)
		default:
			return nil, fmt.Errorf("创建私有仓库 %s/%s 失败（HTTP %d）：%s", owner, name, status, msg)
		}
	}
	expected := owner + "/" + name
	if status != http.StatusCreated || !created.Private || !strings.EqualFold(created.FullName, expected) ||
		!strings.EqualFold(created.CloneURL, "https://github.com/"+expected+".git") {
		return nil, fmt.Errorf("GitHub 返回的仓库归属、地址或私有状态与预期不符，已停止推送，请检查 %s", expected)
	}
	return &created, nil
}

func (c *GitHubClient) doJSON(ctx context.Context, method, endpoint string, body any, dst any) (int, []byte, error) {
	var bodyReader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL()+endpoint, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "ega-cli")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("请求 GitHub API 失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("读取 GitHub API 响应失败: %w", err)
	}
	if dst != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			return resp.StatusCode, raw, fmt.Errorf("解析 GitHub API 响应失败: %w", err)
		}
	}
	return resp.StatusCode, raw, nil
}

func extractGitHubErrorMessage(raw []byte) string {
	var payload struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(raw, &payload); err == nil {
		var parts []string
		if strings.TrimSpace(payload.Message) != "" {
			parts = append(parts, strings.TrimSpace(payload.Message))
		}
		for _, item := range payload.Errors {
			if m := strings.TrimSpace(item.Message); m != "" {
				parts = append(parts, m)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "；")
		}
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "未知错误"
	}
	return trimmed
}

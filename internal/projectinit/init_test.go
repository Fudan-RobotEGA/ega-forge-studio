package projectinit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectDirProtection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, dir := range []string{home, os.TempDir(), filepath.Join(home, "Desktop"), filepath.Join(home, "Documents"), filepath.Join(home, "Downloads")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectDir(dir, "dev"); err == nil {
			t.Errorf("应保护 %s", dir)
		}
	}
	for _, dir := range []string{t.TempDir(), filepath.Join(home, "Desktop", "new", "robot")} {
		st, err := InspectDir(dir, "dev")
		if err != nil || st.Mode != ModeTemplate {
			t.Fatalf("%s: %+v %v", dir, st, err)
		}
	}
	for _, name := range []string{".gitignore", "README.md", ".idea", ".DS_Store", "egaproject.toml"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("invalid"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := InspectDir(dir, "dev"); err == nil {
			t.Errorf("应拒绝含有 %s 的目录", name)
		}
	}
	legacy := t.TempDir()
	for _, name := range []string{"_ega", "config/targets"} {
		if err := os.MkdirAll(filepath.Join(legacy, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(legacy, "CMakeLists.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectDir(legacy, "dev"); err == nil || !strings.Contains(err.Error(), "ega migrate") {
		t.Fatal(err)
	}
}

func TestNestedProjectThroughLink(t *testing.T) {
	parent := t.TempDir()
	if err := os.WriteFile(filepath.Join(parent, "egaproject.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(parent, link); err != nil {
		t.Skip(err)
	}
	if _, err := InspectDir(filepath.Join(link, "child"), "dev"); err == nil {
		t.Fatal("应识别真实父目录中的项目")
	}
}

func TestCopyTemplateExclusive(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	for _, name := range []string{".git", "AGENTS.md", "LICENSE", "CHANGELOG.md", "doc", "README.md", "z.txt"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dst, "z.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyTemplate(dst, src); err == nil {
		t.Fatal("应保留并发创建的文件")
	}
	if data, err := os.ReadFile(filepath.Join(dst, "z.txt")); err != nil || string(data) != "old" {
		t.Fatal(string(data), err)
	}
	if _, err := os.Stat(filepath.Join(dst, "README.md")); !os.IsNotExist(err) {
		t.Fatal("残留部分安装文件")
	}
	files, err := CopyTemplate(t.TempDir(), src)
	if err != nil || strings.Join(files, ",") != "README.md,z.txt" {
		t.Fatal(files, err)
	}
}

func TestGitHubPrivateRepo(t *testing.T) {
	if !SameGitHubRepo("https://github.com/Fudan-RobotEGA/EGA-Forge", "git@github.com:fudan-robotega/ega-forge.git") {
		t.Fatal("应识别同一模板仓库")
	}
	for _, tc := range []struct {
		owner, path string
		private     bool
	}{{"team", "/orgs/team/repos", true}, {"alice", "/user/repos", true}, {"team", "/orgs/team/repos", false}} {
		t.Run(tc.path, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload map[string]any
				if r.URL.Path != tc.path || r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test" || json.NewDecoder(r.Body).Decode(&payload) != nil || payload["private"] != true || payload["auto_init"] != false || payload["name"] != "bot" {
					t.Errorf("请求异常：%s %+v", r.URL.Path, payload)
				}
				w.WriteHeader(201)
				fmt.Fprintf(w, `{"private":%t,"full_name":"%s/bot","clone_url":"https://github.com/%s/bot.git"}`, tc.private, tc.owner, tc.owner)
			}))
			defer srv.Close()
			client := GitHubClient{Token: "test", BaseURL: srv.URL, HTTPClient: srv.Client()}
			_, err := client.CreatePrivateRepo(context.Background(), "alice", tc.owner, "bot", "")
			if (err == nil) != tc.private {
				t.Fatal(err)
			}
		})
	}
}

func TestValidateGitHubRepoName(t *testing.T) {
	for _, valid := range []string{"RM2027_Infantry_Chassis", "infantry-2026", "hero.v1", "a"} {
		if err := ValidateGitHubRepoName(valid); err != nil {
			t.Errorf("合法仓库名 %q 不应报错: %v", valid, err)
		}
	}
	for _, invalid := range []string{"", ".", "..", ".hidden", "trail.", "hero.git", "hero.GIT", "my robot", "步兵机器人", "org/repo", strings.Repeat("a", 101)} {
		if err := ValidateGitHubRepoName(invalid); err == nil {
			t.Errorf("非法仓库名 %q 应被拒绝", invalid)
		}
	}
}

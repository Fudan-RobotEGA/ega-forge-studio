package update

import (
	"errors"
	"testing"
	"time"
)

func TestCheckCacheRefreshAndOffline(t *testing.T) {
	home := t.TempDir()
	file, err := CacheFile(home)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	first := now.UnixMilli()
	// 旧版缓存没有 successAt。
	Write(file, State{CLI: Entry{Latest: "v0.6.3", CheckedAt: first}})
	cli, forge := 0, 0
	req := Request{HomeDir: home, CheckCLI: true, ForgeUpstream: "https://example.org/team", Now: func() time.Time { return now },
		ResolveCLI:   func(time.Duration) (string, error) { cli++; return "", errors.New("offline") },
		ResolveForge: func(_, url string, _ time.Duration) (string, error) { forge++; return "v0.5.2", nil }}
	s := Check(req)
	if cli != 0 || forge != 1 || s.Forge[req.ForgeUpstream].Latest != "v0.5.2" {
		t.Fatal(s)
	}
	now = now.Add(24 * time.Hour)
	s = Check(req)
	if cli != 1 || forge != 2 || !s.CLI.Failed || s.CLI.Latest != "v0.6.3" || s.CLI.SuccessAt != first {
		t.Fatal(s)
	}
	now = now.Add(5 * time.Hour)
	req.ForgeUpstream = "https://example.org/other"
	s = Check(req)
	if cli != 1 || forge != 3 || len(s.Forge) != 2 {
		t.Fatal(s)
	}
	now = now.Add(time.Hour)
	Check(req)
	if cli != 2 || forge != 3 {
		t.Fatalf("失败冷却到期后只应重试 CLI：%d %d", cli, forge)
	}
	req.Force = true
	req.ResolveCLI = func(time.Duration) (string, error) { cli++; return "v0.7.0", nil }
	s = Check(req)
	if cli != 3 || forge != 4 || s.CLI.Failed || s.CLI.Latest != "v0.7.0" || Read(file).CLI != s.CLI {
		t.Fatal(s)
	}
}

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExecutableVersionIsStableContentHash(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%x", sha256.Sum256(data))
	for range 2 {
		got, err := executableVersion()
		if err != nil || got != want {
			t.Fatalf("version = %q, want %q, err %v", got, want, err)
		}
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRunServesAndShutsDown(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuf{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"-addr", "127.0.0.1:0", "-data", dir}, out) }()

	re := regexp.MustCompile(`http://(\S+)/\?token=(\w+)`)
	var m []string
	for deadline := time.Now().Add(5 * time.Second); m == nil && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		m = re.FindStringSubmatch(out.String())
	}
	if m == nil {
		t.Fatalf("no startup URL in output: %q", out.String())
	}
	req, _ := http.NewRequest("GET", "http://"+m[1]+"/api/health", nil)
	req.Header.Set("Authorization", "Bearer "+m[2])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "ok") {
		t.Fatalf("health: %d %s", resp.StatusCode, body)
	}

	req, _ = http.NewRequest("GET", "http://"+m[1]+"/api/terminals", nil)
	req.Header.Set("Authorization", "Bearer "+m[2])
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("terminals: %d %s", resp.StatusCode, body)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
	saved, _ := os.ReadFile(filepath.Join(dir, "token"))
	if strings.TrimSpace(string(saved)) != m[2] {
		t.Fatal("token not persisted")
	}
}

func TestTokenIsStable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "token")
	a, err := loadOrCreateToken(p)
	if err != nil || len(a) != 64 {
		t.Fatalf("token %q, err %v", a, err)
	}
	b, err := loadOrCreateToken(p)
	if err != nil || a != b {
		t.Fatalf("second load %q != %q (err %v)", b, a, err)
	}
}

func TestRunRejectsBadFlags(t *testing.T) {
	if err := run(context.Background(), []string{"-nope"}, io.Discard); err == nil {
		t.Fatal("want flag error")
	}
}

func TestClaudeProjectsFollowsTheCLIConfigDir(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if got := claudeProjects("/home/u"); got != "/home/u/.claude/projects" {
		t.Fatalf("default = %s", got)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "/cfg")
	if got := claudeProjects("/home/u"); got != "/cfg/projects" {
		t.Fatalf("override = %s", got)
	}
}

func TestRunRefusesADataDirInUse(t *testing.T) {
	dir := t.TempDir()
	held, err := lockDataDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	err = run(context.Background(), []string{"-addr", "127.0.0.1:0", "-data", dir}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "another go-chamber is running") {
		t.Fatalf("run err = %v, want another go-chamber is running", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go-chamber.db")); !os.IsNotExist(err) {
		t.Fatalf("database touched before the lock: %v", err)
	}
}

func TestRunPrintsTheTokenOnlyWhenItMadeIt(t *testing.T) {
	dir := t.TempDir()
	for i, wantToken := range []bool{true, false} {
		ctx, cancel := context.WithCancel(context.Background())
		out := &syncBuf{}
		done := make(chan error, 1)
		go func() { done <- run(ctx, []string{"-addr", "127.0.0.1:0", "-data", dir}, out) }()
		for deadline := time.Now().Add(5 * time.Second); !strings.Contains(out.String(), "listening") && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.String(), "?token="); got != wantToken {
			t.Fatalf("run %d: %q", i, out.String())
		}
	}
}

func TestRunOmitsDisabledClaudeAndOpenCode(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &syncBuf{}
	dir := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-addr", "127.0.0.1:0", "-data", dir, "-tmux=false", "-no-claude", "-no-opencode", "-no-antigravity"}, out)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})
	re := regexp.MustCompile(`http://(\S+)/\?token=(\w+)`)
	var match []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		match = re.FindStringSubmatch(out.String())
		if match != nil {
			break
		}
	}
	if match == nil {
		t.Fatalf("no startup URL: %s", out.String())
	}
	req, _ := http.NewRequest("GET", "http://"+match[1]+"/api/agents", nil)
	req.Header.Set("Authorization", "Bearer "+match[2])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var agents []struct {
		Agent string `json:"agent"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&agents); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || len(agents) != 2 || agents[0].Agent != "codex" || agents[1].Agent != "native" {
		t.Fatalf("agents: status %d, %+v", resp.StatusCode, agents)
	}
}

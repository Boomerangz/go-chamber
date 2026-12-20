package chambercfg

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestStoreConfigStateAndTokenResolution(t *testing.T) {
	dir := t.TempDir()
	st := &Store{
		ConfigPath: filepath.Join(dir, "config.yaml"),
		StatePath:  filepath.Join(dir, "state.json"),
	}

	// Missing files load cleanly as empty.
	cfg, err := st.LoadConfig()
	if err != nil || len(cfg.Servers) != 0 {
		t.Fatalf("empty LoadConfig = %+v %v", cfg, err)
	}
	loc, err := st.LoadState()
	if err != nil || len(loc.Servers) != 0 {
		t.Fatalf("empty LoadState = %+v %v", loc, err)
	}

	// Save and reload config with 0600 permissions.
	if err := cfg.UpsertServer(remoteclient.ServerProfile{
		Name:          "home",
		URL:           "https://home.example.com",
		Token:         "tok-inline",
		Transport:     remoteclient.TransportAuto,
		SignalingURL:  "https://signal.example.com",
		ICEServers:    []domain.ICEServer{{URLs: []string{"stun:stun.l.google.com:19302"}}},
		WebRTCTimeout: 10 * time.Second,
		DefaultAgent:  domain.AgentClaude,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(st.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config perm = %o, want 0600", info.Mode().Perm())
	}

	reloaded, err := st.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	p, err := reloaded.GetServer("home")
	if err != nil || p.URL != "https://home.example.com" || p.SignalingURL != "https://signal.example.com" {
		t.Fatalf("reloaded profile = %+v %v", p, err)
	}

	// State save and reload + corrupt state resilience.
	loc.RecordSession("home", "/repo/a", "sess-1")
	if err := st.SaveState(loc); err != nil {
		t.Fatal(err)
	}
	loc2, err := st.LoadState()
	if err != nil || loc2.LastServer != "home" || loc2.Servers["home"].LastSessionID != "sess-1" {
		t.Fatalf("reloaded state = %+v %v", loc2, err)
	}
	if err := os.WriteFile(st.StatePath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	loc3, err := st.LoadState()
	if err != nil || len(loc3.Servers) != 0 {
		t.Fatalf("corrupt state should recover cleanly: %+v %v", loc3, err)
	}

	// Token resolution modes: inline, env, file, missing.
	if tok, err := st.ResolveToken(remoteclient.ServerProfile{Name: "a", Token: "abc"}); err != nil || tok != "abc" {
		t.Fatalf("inline token = %q %v", tok, err)
	}
	t.Setenv("CHAMBER_TEST_TOK", "env-tok")
	if tok, err := st.ResolveToken(remoteclient.ServerProfile{Name: "b", TokenEnv: "CHAMBER_TEST_TOK"}); err != nil || tok != "env-tok" {
		t.Fatalf("env token = %q %v", tok, err)
	}
	if _, err := st.ResolveToken(remoteclient.ServerProfile{Name: "b", TokenEnv: "CHAMBER_MISSING_TOK"}); err == nil {
		t.Fatal("expected error for empty env token")
	}
	tokFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokFile, []byte("  file-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if tok, err := st.ResolveToken(remoteclient.ServerProfile{Name: "c", TokenFile: tokFile}); err != nil || tok != "file-tok" {
		t.Fatalf("file token = %q %v", tok, err)
	}
	if _, err := st.ResolveToken(remoteclient.ServerProfile{Name: "d"}); err == nil {
		t.Fatal("expected error when no token source is configured")
	}

	// DefaultStore respects explicit path, CHAMBER_CONFIG, and XDG_STATE_HOME.
	ds, err := DefaultStore(filepath.Join(dir, "custom.yaml"))
	if err != nil || ds.ConfigPath != filepath.Join(dir, "custom.yaml") {
		t.Fatalf("DefaultStore explicit = %+v %v", ds, err)
	}
	t.Setenv("CHAMBER_CONFIG", filepath.Join(dir, "env.yaml"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "statehome"))
	ds2, err := DefaultStore("")
	if err != nil || ds2.ConfigPath != filepath.Join(dir, "env.yaml") || ds2.StatePath != filepath.Join(dir, "statehome", "chamber", "state.json") {
		t.Fatalf("DefaultStore env = %+v %v", ds2, err)
	}
	t.Setenv("CHAMBER_CONFIG", "")
	t.Setenv("XDG_STATE_HOME", "")
	if ds3, err := DefaultStore(""); err != nil || ds3.ConfigPath == "" || ds3.StatePath == "" {
		t.Fatalf("DefaultStore defaults = %+v %v", ds3, err)
	}
	if expandHome("~/test") == "~/test" || expandHome("~") == "~" {
		t.Fatalf("expandHome failed")
	}

	// Invalid YAML and invalid server profiles return errors on Load/Save.
	if err := st.SaveConfig(remoteclient.Config{Servers: map[string]remoteclient.ServerProfile{"bad": {}}}); err == nil {
		t.Fatal("expected SaveConfig validation error")
	}
	if err := os.WriteFile(st.ConfigPath, []byte("servers:\n  bad:\n    url: ftp://bad\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LoadConfig(); err == nil {
		t.Fatal("expected LoadConfig validation error")
	}
	if err := os.WriteFile(st.ConfigPath, []byte(":::bad-yaml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LoadConfig(); err == nil {
		t.Fatal("expected LoadConfig yaml error")
	}

	// Empty and missing token_file return errors.
	emptyTok := filepath.Join(dir, "empty-token")
	_ = os.WriteFile(emptyTok, []byte("  \n"), 0o600)
	if _, err := st.ResolveToken(remoteclient.ServerProfile{Name: "e", TokenFile: emptyTok}); err == nil {
		t.Fatal("expected error for empty token_file")
	}
	if _, err := st.ResolveToken(remoteclient.ServerProfile{Name: "m", TokenFile: filepath.Join(dir, "missing")}); err == nil {
		t.Fatal("expected error for missing token_file")
	}
}

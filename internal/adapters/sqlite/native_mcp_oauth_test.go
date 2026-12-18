package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
)

func TestNativeMCPOAuthAndSkillPrefsRepo(t *testing.T) {
	ctx := t.Context()
	store, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	// MCP OAuth tokens CRUD
	repo := store.NativeMCPOAuth()
	if tok, err := repo.GetMCPOAuthToken(ctx, "https://mcp.example.test"); err != nil || tok != nil {
		t.Fatalf("initial get = (%+v, %v)", tok, err)
	}
	exp := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	if err := repo.SaveMCPOAuthToken(ctx, extensions.MCPOAuthToken{
		ServerKey:     "https://mcp.example.test",
		ServerURL:     "https://mcp.example.test/mcp",
		ClientID:      "cid-1",
		TokenEndpoint: "https://auth.example.test/token",
		AccessToken:   "acc-1",
		RefreshToken:  "ref-1",
		Scope:         "tools",
		ExpiresAt:     exp,
	}); err != nil {
		t.Fatalf("SaveMCPOAuthToken: %v", err)
	}
	got, err := repo.GetMCPOAuthToken(ctx, "https://mcp.example.test")
	if err != nil || got == nil || got.AccessToken != "acc-1" || got.RefreshToken != "ref-1" || got.TokenType != "Bearer" {
		t.Fatalf("GetMCPOAuthToken = (%+v, %v)", got, err)
	}
	keys, err := repo.ListMCPOAuthKeys(ctx)
	if err != nil || !keys["https://mcp.example.test"] {
		t.Fatalf("ListMCPOAuthKeys = (%+v, %v)", keys, err)
	}
	if err := repo.DeleteMCPOAuthToken(ctx, "https://mcp.example.test"); err != nil {
		t.Fatal(err)
	}
	if tok, err := repo.GetMCPOAuthToken(ctx, "https://mcp.example.test"); err != nil || tok != nil {
		t.Fatalf("after delete = (%+v, %v)", tok, err)
	}

	// Skill prefs CRUD
	prefs := store.NativeSkillPrefs()
	if err := prefs.SetSkillDisabled(ctx, "my-skill", true); err != nil {
		t.Fatal(err)
	}
	disabled, err := prefs.DisabledSkills(ctx)
	if err != nil || !disabled["my-skill"] {
		t.Fatalf("DisabledSkills = (%+v, %v)", disabled, err)
	}
	if err := prefs.SetSkillDisabled(ctx, "my-skill", false); err != nil {
		t.Fatal(err)
	}
	disabled, err = prefs.DisabledSkills(ctx)
	if err != nil || disabled["my-skill"] {
		t.Fatalf("after re-enable DisabledSkills = (%+v, %v)", disabled, err)
	}

	// Upgrade path from user_version 65 -> 67 (drops 0066/0067 tables, rewinds user_version, reopens)
	upgradePath := filepath.Join(t.TempDir(), "upgrade65.db")
	st1, err := Open(upgradePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS agent_pages`,
		`DROP TABLE IF EXISTS native_mcp_oauth_tokens`,
		`DROP TABLE IF EXISTS native_skill_prefs`,
		`PRAGMA user_version = 65`,
	} {
		if _, err := st1.db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := st1.Close(); err != nil {
		t.Fatal(err)
	}
	st2, err := Open(upgradePath)
	if err != nil {
		t.Fatalf("upgrade from 0065 failed: %v", err)
	}
	defer func() { _ = st2.Close() }()
	if err := st2.NativeSkillPrefs().SetSkillDisabled(ctx, "upgraded", true); err != nil {
		t.Fatalf("post-upgrade skill prefs failed: %v", err)
	}
}

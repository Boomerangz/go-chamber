package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeMCPStoresScopeAndDisabledStateAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.db")
	ctx := context.Background()
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	server := nativecore.NativeMCPEntry{MCPConnection: domain.MCPConnection{Name: "tools", URL: "https://example.test/mcp", HeaderEnv: map[string]string{"Authorization": "MCP_AUTH"}}, Enabled: true}
	if err := store.NativeMCP().SaveNativeMCP(ctx, "", server); err != nil {
		t.Fatal(err)
	}
	server.Enabled = false
	if err := store.NativeMCP().SaveNativeMCP(ctx, "/project", server); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for scope, enabled := range map[string]bool{"": true, "/project": false} {
		entries, err := store.NativeMCP().ListNativeMCP(ctx, scope)
		if err != nil || len(entries) != 1 || entries[0].Enabled != enabled || entries[0].HeaderEnv["Authorization"] != "MCP_AUTH" {
			t.Fatalf("%s: %+v %v", scope, entries, err)
		}
	}
	if err := store.NativeMCP().DeleteNativeMCP(ctx, "/project", "tools"); err != nil {
		t.Fatal(err)
	}
	entries, err := store.NativeMCP().ListNativeMCP(ctx, "/project")
	if err != nil || len(entries) != 0 {
		t.Fatalf("removed entry: %+v %v", entries, err)
	}
}

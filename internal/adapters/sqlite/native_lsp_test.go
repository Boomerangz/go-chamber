package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeLSPRepoCRUDReopenAndMigrationUpgrade(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "lsp.db")
	store, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	repo := store.NativeLSP()
	srv := nativecore.LSPServer{
		Name:       "gopls",
		Enabled:    true,
		Scope:      "personal",
		Command:    "gopls",
		Args:       []string{"serve"},
		Extensions: map[string]string{".go": "go"},
	}
	if err := repo.SaveNativeLSP(ctx, "", srv); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen verifies persistence across restarts
	store2, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store2.Close()
	list, err := store2.NativeLSP().ListNativeLSP(ctx, "")
	if err != nil || len(list) != 1 || list[0].Command != "gopls" {
		t.Fatalf("after reopen list = %+v, err=%v", list, err)
	}
	if err := store2.NativeLSP().DeleteNativeLSP(ctx, "", "gopls"); err != nil {
		t.Fatal(err)
	}
	after, err := store2.NativeLSP().ListNativeLSP(ctx, "")
	if err != nil || len(after) != 0 {
		t.Fatalf("after delete = %+v, err=%v", after, err)
	}

	// Simulate pre-0065 database (drop table & set user_version=64) and verify upgrade preserves existing sessions
	upgradePath := filepath.Join(t.TempDir(), "upgrade.db")
	upStore, err := Open(upgradePath)
	if err != nil {
		t.Fatal(err)
	}
	sess, _ := domain.NewSession("existing-s1", domain.AgentNative, "/proj")
	if err := upStore.Sessions().Save(ctx, sess.Snapshot()); err != nil {
		t.Fatal(err)
	}
	_ = upStore.Close()

	rawDB, err := sql.Open("sqlite", upgradePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`DROP TABLE native_lsp_servers; PRAGMA user_version = 64;`); err != nil {
		t.Fatal(err)
	}
	_ = rawDB.Close()

	upgraded, err := Open(upgradePath)
	if err != nil {
		t.Fatalf("upgrade from 0064 failed: %v", err)
	}
	defer upgraded.Close()
	gotSess, err := upgraded.Sessions().Get(ctx, "existing-s1")
	if err != nil || gotSess.ID != "existing-s1" {
		t.Fatalf("existing session lost on upgrade: %+v, err=%v", gotSess, err)
	}
	if err := upgraded.NativeLSP().SaveNativeLSP(ctx, "/proj", srv); err != nil {
		t.Fatalf("save after upgrade: %v", err)
	}
}

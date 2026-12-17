package openai

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenRouterKeyStorePrioritySaveClearAndImport(t *testing.T) {
	dir := t.TempDir()
	managed := filepath.Join(dir, "native", "openrouter.key")
	legacyFile := filepath.Join(dir, "legacy.key")
	if err := os.WriteFile(legacyFile, []byte("sk-or-legacy\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := &OpenRouterKeyStore{
		ManagedPath: managed,
		Legacy:      KeyFile{Path: legacyFile},
		EnvKey:      "sk-or-env",
	}

	// Priority: file > env when managed does not exist.
	st := store.Status(context.Background())
	if !st.Configured || st.Source != "file" || !st.CanImport || st.Managed {
		t.Fatalf("unexpected initial status: %+v", st)
	}
	creds, err := store.Credential(context.Background())
	if err != nil || creds.Token != "sk-or-legacy" {
		t.Fatalf("creds=%+v err=%v", creds, err)
	}

	// Import writes managed file without echoing secret.
	if err := store.Import(context.Background()); err != nil {
		t.Fatalf("Import: %v", err)
	}
	info, err := os.Stat(managed)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("managed file mode = %v, err=%v", info.Mode().Perm(), err)
	}
	if st := store.Status(context.Background()); st.Source != "managed" || !st.Managed || st.CanImport {
		t.Fatalf("status after import = %+v", st)
	}

	// Save replaces managed key; invalid key rejected without echoing key.
	if err := store.Save(context.Background(), "bad $secret key"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("invalid key err = %v", err)
	}
	if err := store.Save(context.Background(), "sk-or-new"); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if creds, err := store.Credential(context.Background()); err != nil || creds.Token != "sk-or-new" {
		t.Fatalf("after Save creds=%+v err=%v", creds, err)
	}

	// Clear removes managed file and falls back to legacy.
	if err := store.Clear(context.Background()); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if st := store.Status(context.Background()); st.Source != "file" || st.Managed {
		t.Fatalf("status after clear = %+v", st)
	}
}

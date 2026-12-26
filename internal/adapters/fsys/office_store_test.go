package fsys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfficeStorePutPDFRemovesTempOnRenameFailure(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	store := OfficeStore{DataDir: dataDir}
	cacheDir := filepath.Join(dataDir, "office-cache", "s1")
	target := filepath.Join(cacheDir, "k1.pdf")
	// Placing a non-empty directory at the destination guarantees os.Rename fails.
	if err := os.MkdirAll(filepath.Join(target, "child"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.PutPDF("s1", "k1", []byte("%PDF-1.4")); err == nil {
		t.Fatal("expected rename error")
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".pdf-") {
			t.Fatalf("temp file leaked after rename failure: %s", entry.Name())
		}
	}
}

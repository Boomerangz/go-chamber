package fsys

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/sessionio"
)

func TestWorkspaceBrowserFSListAndOpen(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), []byte("h"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.md"), []byte("# Hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	fs := WorkspaceBrowserFS{}
	list, err := fs.List(context.Background(), dir, "", sessionio.WorkspaceListOptions{Limit: 10})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	// .hidden excluded by default; sub dir first, then escape.txt (other) & readme.md
	if len(list.Entries) != 3 || list.Entries[0].Name != "sub" || list.Entries[0].Kind != "dir" {
		t.Fatalf("unexpected list: %+v", list.Entries)
	}
	var escapeKind string
	for _, e := range list.Entries {
		if e.Name == "escape.txt" {
			escapeKind = e.Kind
		}
	}
	if escapeKind != "other" {
		t.Fatalf("escape.txt kind = %q, want other", escapeKind)
	}

	// Hidden=true includes .hidden
	listHidden, err := fs.List(context.Background(), dir, "", sessionio.WorkspaceListOptions{Hidden: true, Limit: 2})
	if err != nil || !listHidden.Truncated || len(listHidden.Entries) != 2 {
		t.Fatalf("hidden/limit: %+v err=%v", listHidden, err)
	}

	// Open regular file works
	rc, size, err := fs.Open(context.Background(), dir, "readme.md")
	if err != nil || size != 4 {
		t.Fatalf("Open readme.md: size=%d err=%v", size, err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "# Hi" {
		t.Fatalf("content = %q", string(b))
	}

	// Symlink escape rejected
	if _, _, err := fs.Open(context.Background(), dir, "escape.txt"); !errors.Is(err, sessionio.ErrWorkspaceOutside) {
		t.Fatalf("expected ErrWorkspaceOutside for escape symlink, got %v", err)
	}
}

package fsys

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestSessionFilesEraseTheSessionsImagesAndHandoffs(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	mine, err := TranscriptFiles{Root: root}.WriteTranscript(ctx, "s1", "handoff")
	if err != nil {
		t.Fatal(err)
	}
	other, err := TranscriptFiles{Root: root}.WriteTranscript(ctx, "s10", "someone else's")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"images/s1/a.png", "images/s10/b.png", "outputs/s1/shell.txt"} {
		write(t, filepath.Join(root, p))
	}

	if err := (SessionFiles{Root: root}).EraseSession(ctx, "s1"); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{mine, filepath.Join(root, "images", "s1"), filepath.Join(root, "outputs", "s1")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s still there: %v", gone, err)
		}
	}
	for _, kept := range []string{other, filepath.Join(root, "images", "s10", "b.png")} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("%s erased with another session: %v", kept, err)
		}
	}
	// Nothing to erase is no failure.
	if err := (SessionFiles{Root: root}).EraseSession(ctx, "never"); err != nil {
		t.Fatal(err)
	}
}

func TestSessionFilesRefuseAnIDThatIsAPath(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "keep"))
	for _, id := range []string{"", ".", "..", "../keep", "a/b"} {
		if err := (SessionFiles{Root: root}).EraseSession(context.Background(), domain.SessionID(id)); err == nil {
			t.Fatalf("id %q accepted", id)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "keep")); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

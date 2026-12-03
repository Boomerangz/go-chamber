package fsys

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadWorkspaceTextUsesBoundedFilesUnderTheSessionRoot(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "in root.txt"), "usable file")
	write(filepath.Join(root, "empty.txt"), "")
	write(filepath.Join(root, "binary.txt"), "file\x00data")
	write(filepath.Join(root, "large.txt"), strings.Repeat("x", 30))
	outside := filepath.Join(other, "outside.txt")
	write(outside, "outside-secret")
	if err := os.Symlink(outside, filepath.Join(root, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("in root.txt", filepath.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{"in root.txt": "usable file", "link.txt": "usable file", "empty.txt": ""} {
		got, err := ReadWorkspaceText(t.Context(), root, path, 20)
		if err != nil || got != want {
			t.Fatalf("%q = %q, %v; want %q", path, got, err, want)
		}
	}
	for _, path := range []string{outside, "escape.txt", "missing.txt", "../outside.txt", ".", "binary.txt", "large.txt"} {
		got, err := ReadWorkspaceText(t.Context(), root, path, 20)
		if err == nil || got != "" || strings.Contains(err.Error(), other) {
			t.Fatalf("rejected path %q: got %q, %v", path, got, err)
		}
	}
}

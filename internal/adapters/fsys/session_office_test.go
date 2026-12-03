package fsys

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCopyOfficeAttachmentsOwnsCopiesAndRollsBackAnIncompleteBatch(t *testing.T) {
	root := t.TempDir()
	files := SessionFiles{Root: root}
	source := filepath.Join(root, "office", "source")
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	id, missing := strings.Repeat("a", 32)+".docx", strings.Repeat("b", 32)+".ods"
	data := []byte("unaltered original")
	if err := os.WriteFile(filepath.Join(source, id), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := files.CopyOfficeAttachments(t.Context(), "source", "incomplete", []string{id, missing}); err == nil {
		t.Fatal("missing original did not fail the batch")
	}
	if _, err := os.Stat(filepath.Join(root, "office", "incomplete", id)); !os.IsNotExist(err) {
		t.Fatalf("partial copy survived: %v", err)
	}
	copied, err := files.CopyAvailableOfficeAttachments(t.Context(), "source", "fork", []string{missing, id, id})
	if err != nil || !slices.Equal(copied, []string{id}) {
		t.Fatalf("fork copied %v, %v", copied, err)
	}
	if err := files.CopyOfficeAttachments(t.Context(), "source", "destination", []string{id, id}); err != nil {
		t.Fatal(err)
	}
	if err := files.EraseSession(t.Context(), "source"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "office", "destination", id))
	if err != nil || string(got) != string(data) {
		t.Fatalf("copy = %q, %v", got, err)
	}
	if err := files.CopyOfficeAttachments(t.Context(), "destination", "invalid", []string{"../" + id}); err == nil {
		t.Fatal("accepted a path in an attachment ID")
	}
}

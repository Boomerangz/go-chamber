package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFusionSnapshotIncludesWorkingFilesAndDoesNotTouchHeadOrIndex(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	repo := Repo{}
	head, err := repo.ResolveWorktreeBase(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "a.txt"), "staged version\n")
	sh(t, dir, "add", "a.txt")
	write(t, filepath.Join(dir, "a.txt"), "working version\n")
	write(t, filepath.Join(dir, "visible.txt"), "new file\n")
	write(t, filepath.Join(dir, "ignored.txt"), "do not snapshot\n")
	before, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	ref := "refs/chamber/fusion/test/source"
	commit, err := repo.SnapshotWorktree(ctx, dir, ref)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil || string(before) != string(after) {
		t.Fatal("snapshot changed the live git index", err)
	}
	if got, err := repo.ResolveWorktreeBase(ctx, dir, ""); err != nil || got != head {
		t.Fatalf("head = %q, %v", got, err)
	}
	patch, over, err := repo.FusionPatch(ctx, dir, head, commit, 8192)
	if err != nil || over || !strings.Contains(patch, "+working version") || !strings.Contains(patch, "+new file") || strings.Contains(patch, "do not snapshot") {
		t.Fatalf("diff = %q, over = %v, %v", patch, over, err)
	}
	if _, over, err := repo.FusionPatch(ctx, dir, head, commit, 10); err != nil || !over {
		t.Fatalf("large patch: over = %v, %v", over, err)
	}
}

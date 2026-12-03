package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotForCleanupRetainsStagedAndWorkingVersions(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	repo := Repo{}
	worktree, err := repo.AddWorktree(ctx, dir, filepath.Join(t.TempDir(), "candidate"), "chamber/candidate")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(worktree.Path, "a.txt"), "the staged version\n")
	sh(t, worktree.Path, "add", "a.txt")
	write(t, filepath.Join(worktree.Path, "a.txt"), "the working version\n")
	write(t, filepath.Join(worktree.Path, "new.txt"), "untracked file\n")
	index := keepGitOutput(t, worktree.Path, "rev-parse", "--path-format=absolute", "--git-path", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	ref := "refs/chamber/keep/group/candidate/attempt"
	head, err := repo.SnapshotForCleanup(ctx, worktree, ref)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(index)
	if err != nil || string(before) != string(after) || keepGitOutput(t, worktree.Path, "rev-parse", "HEAD") != head {
		t.Fatalf("original checkout changed: %v", err)
	}
	if err := repo.RemoveWorktree(ctx, worktree, true); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteSnapshotBranch(ctx, worktree, head); err != nil {
		t.Fatal(err)
	}
	for file, expected := range map[string]string{
		ref + ":a.txt": "the working version", ref + "^:a.txt": "the staged version", ref + ":new.txt": "untracked file",
	} {
		if got := keepGitOutput(t, dir, "show", file); !strings.Contains(got, expected) {
			t.Fatalf("%s has %q, want %q", file, got, expected)
		}
	}
	if got := keepGitOutput(t, dir, "for-each-ref", "refs/heads/"+worktree.Branch); got != "" {
		t.Fatalf("branch still exists: %s", got)
	}
}

func keepGitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := run(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func TestSnapshotForCleanupRejectsNestedRepositoryAndKeepsMovedBranch(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	repo := Repo{}
	wt, err := repo.AddWorktree(ctx, dir, filepath.Join(t.TempDir(), "candidate"), "chamber/candidate")
	if err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(wt.Path, "nested")
	sh(t, wt.Path, "init", "-q", nested)
	sh(t, nested, "commit", "--allow-empty", "-qm", "local nested history")
	if _, err := repo.SnapshotForCleanup(ctx, wt, "refs/chamber/keep/nested"); err == nil || !strings.Contains(err.Error(), "nested") {
		t.Fatalf("the snapshot accepted a nested repository: %v", err)
	}
	if err := repo.DeleteSnapshotBranch(ctx, wt, strings.Repeat("0", 40)); err == nil || !strings.Contains(err.Error(), "moved") {
		t.Fatalf("a branch at an unexpected commit was deleted: %v", err)
	}
}

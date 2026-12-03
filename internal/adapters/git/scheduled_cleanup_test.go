package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestScheduledCleanupChecksIdentityAndIgnoredFiles(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	repo := Repo{}
	worktree, err := repo.AddWorktree(ctx, dir, filepath.Join(t.TempDir(), "scheduled"), "chamber/scheduled-probe")
	if err != nil {
		t.Fatal(err)
	}
	const id = "scheduled-run"
	if err := repo.RecordScheduledWorktree(ctx, worktree, id); err != nil {
		t.Fatal(err)
	}
	if err := repo.CheckScheduledWorktree(ctx, worktree, id); err != nil {
		t.Fatalf("clean worktree rejected: %v", err)
	}
	exclude := keepGitOutput(t, worktree.Path, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	write(t, exclude, "keep-local.txt\n")
	write(t, filepath.Join(worktree.Path, "keep-local.txt"), "ignored output\n")
	if err := repo.CheckScheduledWorktree(ctx, worktree, id); !errors.Is(err, app.ErrWorktreeDirty) {
		t.Fatalf("ignored output was not protected: %v", err)
	}
	if err := repo.CheckScheduledWorktree(ctx, worktree, "another-run"); !errors.Is(err, app.ErrScheduledWorktreeChanged) {
		t.Fatalf("different ownership accepted: %v", err)
	}
}

func TestScheduledCleanupRejectsReplacementCheckout(t *testing.T) {
	ctx := t.Context()
	dir := newRepo(t)
	repo := Repo{}
	path := filepath.Join(t.TempDir(), "scheduled")
	wt, err := repo.AddWorktree(ctx, dir, path, "chamber/scheduled-replacement")
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordScheduledWorktree(ctx, wt, "scheduled-run"); err != nil {
		t.Fatal(err)
	}
	if err := repo.RemoveWorktree(ctx, wt, false); err != nil {
		t.Fatal(err)
	}
	keepGitOutput(t, dir, "worktree", "add", path, wt.Branch)
	if err := repo.CheckScheduledWorktree(ctx, wt, "scheduled-run"); !errors.Is(err, app.ErrScheduledWorktreeChanged) {
		t.Fatalf("replacement checkout accepted: %v", err)
	}
}

func TestScheduledCleanupRejectsSwappedDirectoryWithOriginalGitLink(t *testing.T) {
	ctx := t.Context()
	dir := newRepo(t)
	repo := Repo{}
	path := filepath.Join(t.TempDir(), "scheduled")
	wt, err := repo.AddWorktree(ctx, dir, path, "chamber/scheduled-swapped")
	if err != nil {
		t.Fatal(err)
	}
	const id = "scheduled-run"
	if err := repo.RecordScheduledWorktree(ctx, wt, id); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+"-original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".git", ".gitignore", "a.txt"} {
		data, err := os.ReadFile(filepath.Join(path+"-original", name))
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(path, name), string(data))
	}
	if err := repo.CheckScheduledWorktree(ctx, wt, id); !errors.Is(err, app.ErrScheduledWorktreeChanged) {
		t.Fatalf("replacement with the original .git link accepted: %v", err)
	}
}

func TestScheduledBranchPruningPreservesNewCommits(t *testing.T) {
	ctx := t.Context()
	dir := newRepo(t)
	repo := Repo{}
	wt, err := repo.AddWorktree(ctx, dir, filepath.Join(t.TempDir(), "scheduled"), "chamber/scheduled-commits")
	if err != nil {
		t.Fatal(err)
	}
	if pruned, err := repo.PruneScheduledWorktreeBranch(ctx, wt); pruned || err != nil {
		t.Fatalf("checked-out branch could be pruned: %v, %v", pruned, err)
	}
	keepGitOutput(t, wt.Path, "commit", "--allow-empty", "-m", "scheduled result")
	head := keepGitOutput(t, wt.Path, "rev-parse", "HEAD")
	if err := repo.RemoveWorktree(ctx, wt, false); err != nil {
		t.Fatal(err)
	}
	if pruned, err := repo.PruneScheduledWorktreeBranch(ctx, wt); pruned || err != nil {
		t.Fatalf("branch with new commits could be pruned: %v, %v", pruned, err)
	}
	if got := keepGitOutput(t, dir, "rev-parse", wt.Branch); got != head {
		t.Fatalf("retained head = %s, want %s", got, head)
	}
}

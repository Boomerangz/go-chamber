package git

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBoardFindsNestedGitCheckoutsAndGitfiles(t *testing.T) {
	root := t.TempDir()
	sh(t, root, "init", "-q")
	nested := filepath.Join(root, "components", "code")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	sh(t, nested, "init", "-q")
	sh(t, nested, "commit", "--allow-empty", "-qm", "fixture commit")
	linked := filepath.Join(root, "linked")
	sh(t, nested, "worktree", "add", "--detach", linked)
	outside := t.TempDir()
	sh(t, outside, "init", "-q")
	if err := os.Symlink(outside, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(root, "ordinary")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	repo := Repo{}
	got, err := repo.GitCheckouts(t.Context(), root)
	if err != nil || !reflect.DeepEqual(got, []string{"components/code", "linked"}) {
		t.Fatalf("checkouts %v, %v", got, err)
	}
	for _, path := range got {
		dir, err := repo.GitCheckout(t.Context(), root, path)
		if expected, _ := filepath.EvalSymlinks(filepath.Join(root, path)); err != nil || dir != expected {
			t.Fatalf("%s resolved to %s, %v, want %s", path, dir, err, expected)
		}
	}
	for _, path := range []string{".", "../escape", outside, "alias", "ordinary", "components//code"} {
		if dir, err := repo.GitCheckout(t.Context(), root, path); err == nil || dir != "" {
			t.Fatalf("foreign or non-repository %q resolved to %q, %v", path, dir, err)
		}
	}
}

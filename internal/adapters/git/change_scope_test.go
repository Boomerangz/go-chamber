package git

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestChangeScopesCompareTheIndexWorkingTreeAndBranchSeparately(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	repo := Repo{}
	path := filepath.Join(dir, "a.txt")
	sh(t, dir, "switch", "-qc", "feature")
	write(t, path, "committed\n")
	sh(t, dir, "commit", "-qam", "branch change")
	write(t, path, "staged\n")
	sh(t, dir, "add", "a.txt")
	write(t, path, "working\n")
	write(t, filepath.Join(dir, "new.txt"), "untracked\n")

	for _, tc := range []struct {
		scope     app.ChangeScope
		from, to  string
		untracked bool
	}{
		{app.ChangeUncommitted, "committed", "working", true},
		{app.ChangeStaged, "committed", "staged", false},
		{app.ChangeUnstaged, "staged", "working", true},
		{app.ChangeBranch, "one", "committed", false},
	} {
		t.Run(string(tc.scope), func(t *testing.T) {
			files, err := repo.ChangesInScope(ctx, dir, "HEAD", tc.scope)
			if err != nil || len(files) == 0 || files[0].Path != "a.txt" || (len(files) == 2) != tc.untracked {
				t.Fatalf("changes = %+v, %v", files, err)
			}
			patch, err := repo.FileDiffInScope(ctx, dir, "HEAD", "a.txt", tc.scope)
			if err != nil || !strings.Contains(patch, "-"+tc.from+"\n+"+tc.to+"\n") {
				t.Fatalf("diff = %q, %v", patch, err)
			}
			patch, err = repo.FileDiffInScope(ctx, dir, "HEAD", "new.txt", tc.scope)
			if err != nil || strings.Contains(patch, "+untracked\n") != tc.untracked {
				t.Fatalf("untracked diff = %q, %v", patch, err)
			}
		})
	}
}

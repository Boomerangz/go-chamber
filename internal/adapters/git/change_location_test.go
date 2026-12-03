package git

import (
	"context"
	"testing"
)

func TestChangeLocationIdentifiesABranchOrDetachedCommit(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	sh(t, dir, "switch", "-qc", "feature-comment")
	git := Repo{}
	source := git.ChangeLocation(ctx, dir)
	if source.Branch != "feature-comment" || len(source.Commit) < 40 {
		t.Fatalf("current location %+v", source)
	}
	sh(t, dir, "switch", "--detach", "-q")
	detached := git.ChangeLocation(ctx, dir)
	if detached.Branch != "" || detached.Commit != source.Commit {
		t.Fatalf("detached location %+v, source %+v", detached, source)
	}
	unborn := t.TempDir()
	sh(t, unborn, "init", "-qb", "new-project")
	first := git.ChangeLocation(ctx, unborn)
	if first.Branch != "new-project" || first.Commit != "" {
		t.Fatalf("unborn location %+v", first)
	}
}

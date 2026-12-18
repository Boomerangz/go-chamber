package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/app"
	appknowledge "github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestProjectKnowledgeSharesCheckoutAndRejectsStaleEdits(t *testing.T) {
	ctx := t.Context()
	root, worktree, other := t.TempDir(), t.TempDir(), t.TempDir()
	db := filepath.Join(t.TempDir(), "knowledge.db")
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(_ context.Context, folder string) (string, error) {
		if folder == root || folder == worktree {
			return root, nil
		}
		return "", app.ErrNotRepository
	}
	service := func(db *Store) *appknowledge.ProjectKnowledge {
		return appknowledge.NewProjectKnowledge(db.ProjectKnowledge(), resolve, fsys.Reader{}, time.Now)
	}
	knowledge := service(store)
	base, err := knowledge.Resolve(ctx, root)
	if err != nil || !base.Git {
		t.Fatalf("resolve main = %+v, %v", base, err)
	}
	linked, err := knowledge.Resolve(ctx, worktree)
	if err != nil || linked != base {
		t.Fatalf("resolve worktree = %+v, %v", linked, err)
	}
	external, err := knowledge.Resolve(ctx, other)
	if err != nil || external == base {
		t.Fatalf("resolve unrelated project = %+v, %v", external, err)
	}
	note, err := knowledge.Save(ctx, base, domain.ProjectEntry{Kind: "note", Title: "Decision", Body: "Use SQLite."}, false)
	if err != nil || note.ID == "" || note.Revision != 1 {
		t.Fatalf("created note = %+v, %v", note, err)
	}
	plan, err := knowledge.Save(ctx, linked, domain.ProjectEntry{Kind: "plan", Title: "Migration", Body: "## Steps\n- [x] Schema\n- [ ] UI"}, true)
	if err != nil || !plan.FromAgent {
		t.Fatalf("created plan = %+v, %v", plan, err)
	}
	todo, err := knowledge.Save(ctx, linked, domain.ProjectEntry{Kind: "todo", Title: "Verify migration"}, false)
	if err != nil {
		t.Fatal(err)
	}
	todo.Done = true
	if _, err := knowledge.Save(ctx, base, todo, false); err != nil {
		t.Fatal(err)
	}
	stale := note
	note.Body = "Use SQLite with WAL."
	if _, err := knowledge.Save(ctx, linked, note, true); err != nil {
		t.Fatal(err)
	}
	if _, err := knowledge.Save(ctx, base, stale, false); !errors.Is(err, appknowledge.ErrProjectEntryChanged) {
		t.Fatalf("stale save = %v", err)
	}
	if err := knowledge.Delete(ctx, external, plan.ID, plan.Revision); !errors.Is(err, appknowledge.ErrProjectEntryMissing) {
		t.Fatalf("cross-project deletion = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	knowledge = service(store)
	entries, err := knowledge.List(ctx, linked)
	if err != nil || len(entries) != 3 {
		t.Fatalf("persisted entries = %+v, %v", entries, err)
	}
	got, err := knowledge.Get(ctx, base, note.ID)
	if err != nil || got.Body != note.Body || got.Revision != 2 || got.FromAgent {
		t.Fatalf("updated note = %+v, %v", got, err)
	}
}

package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	appknowledge "github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestProjectKnowledgePinsAreScopedAndSurviveRestart(t *testing.T) {
	ctx := t.Context()
	root, worktree, foreign := t.TempDir(), t.TempDir(), t.TempDir()
	db := filepath.Join(t.TempDir(), "pinned.db")
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	for id, folder := range map[domain.SessionID]string{"original": root, "linked": worktree, "foreign": foreign} {
		session, err := domain.NewSession(id, domain.AgentNative, folder)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Sessions().Save(ctx, session.Snapshot()); err != nil {
			t.Fatal(err)
		}
	}
	service := func(db *Store) *appknowledge.ProjectKnowledge {
		return appknowledge.NewProjectKnowledge(db.ProjectKnowledge(), func(_ context.Context, folder string) (string, error) {
			if folder == worktree {
				return root, nil
			}
			return folder, nil
		}, fsys.Reader{}, time.Now).WithSessions(db.Sessions())
	}
	knowledge := service(store)
	scope, err := knowledge.Resolve(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := knowledge.Save(ctx, scope, domain.ProjectEntry{Kind: "plan", Title: "Plan", Body: "Original"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := knowledge.SetPin(ctx, scope, "foreign", plan.ID, true); !errors.Is(err, appknowledge.ErrProjectPinSession) {
		t.Fatalf("cross-project pin = %v", err)
	}
	todo, err := knowledge.Save(ctx, scope, domain.ProjectEntry{Kind: "todo", Title: "Verify"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := knowledge.SetPin(ctx, scope, "linked", todo.ID, true); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("pinning a todo = %v", err)
	}
	if err := knowledge.SetPin(ctx, scope, "linked", plan.ID, true); err != nil {
		t.Fatal(err)
	}
	plan.Body = "Updated"
	if plan, err = knowledge.Save(ctx, scope, plan, true); err != nil {
		t.Fatal(err)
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
	pins, err := knowledge.Pins(ctx, scope, "linked")
	if err != nil || len(pins) != 1 || pins[0].Body != "Updated" {
		t.Fatalf("pinned after reopening = %+v, %v", pins, err)
	}
	if pins, err := knowledge.Pins(ctx, scope, "original"); err != nil || len(pins) > 0 {
		t.Fatalf("other session's pins = %+v, %v", pins, err)
	}
	if err := knowledge.SetPin(ctx, scope, "linked", plan.ID, false); err != nil {
		t.Fatal(err)
	}
	if pins, err := knowledge.Pins(ctx, scope, "linked"); err != nil || len(pins) != 0 {
		t.Fatalf("pins after clearing = %+v, %v", pins, err)
	}
	if err := knowledge.SetPin(ctx, scope, "linked", plan.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := knowledge.Delete(ctx, scope, plan.ID, plan.Revision); err != nil {
		t.Fatal(err)
	}
	if pins, err := knowledge.Pins(ctx, scope, "linked"); err != nil || len(pins) > 0 {
		t.Fatalf("deleted plan's pins = %+v, %v", pins, err)
	}
}

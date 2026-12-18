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

func TestPlanSessionLinksPersistAndClearWhenTheSessionIsDeleted(t *testing.T) {
	ctx := t.Context()
	root, checkout, other := t.TempDir(), t.TempDir(), t.TempDir()
	file := filepath.Join(t.TempDir(), "plan-sessions.db")
	store, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	newService := func(db *Store) *appknowledge.ProjectKnowledge {
		return appknowledge.NewProjectKnowledge(db.ProjectKnowledge(), func(_ context.Context, dir string) (string, error) {
			if dir == checkout {
				return root, nil
			}
			return dir, nil
		}, fsys.Reader{}, time.Now).WithSessions(db.Sessions())
	}
	for id, dir := range map[domain.SessionID]string{"implementation": checkout, "foreign": other} {
		session, err := domain.NewSession(id, domain.AgentNative, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Sessions().Save(ctx, session.Snapshot()); err != nil {
			t.Fatal(err)
		}
	}
	knowledge := newService(store)
	scope, err := knowledge.Resolve(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := knowledge.Save(ctx, scope, domain.ProjectEntry{Kind: domain.ProjectPlan, Title: "Plan", Body: "Original"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := knowledge.LinkPlanSession(ctx, scope, plan.ID, plan.Revision, "foreign"); !errors.Is(err, appknowledge.ErrProjectPlanSession) {
		t.Fatalf("foreign link = %v", err)
	}
	linked, err := knowledge.LinkPlanSession(ctx, scope, plan.ID, plan.Revision, "implementation")
	if err != nil || linked.SessionID != "implementation" || linked.Revision != plan.Revision+1 {
		t.Fatalf("link = %+v, %v", linked, err)
	}
	if _, err := knowledge.LinkPlanSession(ctx, scope, plan.ID, plan.Revision, ""); !errors.Is(err, appknowledge.ErrProjectEntryChanged) {
		t.Fatalf("stale unlink = %v", err)
	}
	linked.Body = "Edited"
	linked, err = knowledge.Save(ctx, scope, linked, false)
	if err != nil || linked.SessionID != "implementation" {
		t.Fatalf("save body preserved link = %+v, %v", linked, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	knowledge = newService(store)
	persisted, err := knowledge.Get(ctx, scope, plan.ID)
	if err != nil || persisted.SessionID != linked.SessionID || persisted.Body != "Edited" {
		t.Fatalf("after restart = %+v, %v", persisted, err)
	}
	if err := store.EraseSession(ctx, "implementation"); err != nil {
		t.Fatal(err)
	}
	cleared, err := knowledge.Get(ctx, scope, plan.ID)
	if err != nil || cleared.SessionID != "" || cleared.Revision != persisted.Revision+1 || cleared.Body != persisted.Body {
		t.Fatalf("after session deletion = %+v, %v", cleared, err)
	}
}

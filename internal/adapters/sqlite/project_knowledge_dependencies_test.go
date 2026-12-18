package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	appknowledge "github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestProjectDependenciesFollowPlanAndCleanUpWithRevisions(t *testing.T) {
	ctx := t.Context()
	store := openTest(t)
	knowledge := appknowledge.NewProjectKnowledge(store.ProjectKnowledge(), func(_ context.Context, folder string) (string, error) {
		return folder, nil
	}, fsys.Reader{}, time.Now)
	scope, err := knowledge.Resolve(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	save := func(entry domain.ProjectEntry) domain.ProjectEntry {
		t.Helper()
		updated, err := knowledge.Save(ctx, scope, entry, false)
		if err != nil {
			t.Fatal(err)
		}
		return updated
	}
	get := func(id string) domain.ProjectEntry {
		t.Helper()
		entry, err := knowledge.Get(ctx, scope, id)
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	plan := save(domain.ProjectEntry{Kind: "plan", Title: "Release"})
	other := save(domain.ProjectEntry{Kind: "plan", Title: "Unrelated"})
	base := save(domain.ProjectEntry{Kind: "todo", Title: "Build", PlanID: plan.ID})
	verify := save(domain.ProjectEntry{Kind: "todo", Title: "Verify", PlanID: plan.ID, DependsOn: []string{base.ID}})
	deploy := save(domain.ProjectEntry{Kind: "todo", Title: "Deploy", PlanID: plan.ID, DependsOn: []string{verify.ID}})
	smoke := save(domain.ProjectEntry{Kind: "todo", Title: "Smoke check", PlanID: plan.ID, DependsOn: []string{base.ID}})
	note := save(domain.ProjectEntry{Kind: "note", Title: "Decision", PlanID: plan.ID})
	if base.Blocked || !verify.Blocked || !deploy.Blocked {
		t.Fatalf("unexpected initial readiness: %+v, %+v, %+v", base, verify, deploy)
	}
	for _, candidate := range []domain.ProjectEntry{
		{Kind: "todo", Title: "Cross-plan", PlanID: other.ID, DependsOn: []string{base.ID}},
		{Kind: "todo", Title: "With a note dependency", PlanID: plan.ID, DependsOn: []string{note.ID}},
		{Kind: "todo", Title: "With no plan", DependsOn: []string{base.ID}},
		{Kind: "note", Title: "Unrelated note", PlanID: base.ID},
	} {
		if _, err := knowledge.Save(ctx, scope, candidate, true); !errors.Is(err, domain.ErrInvalidProjectEntry) {
			t.Fatalf("bad link accepted: %+v, %v", candidate, err)
		}
	}
	base.DependsOn = []string{deploy.ID}
	if _, err := knowledge.Save(ctx, scope, base, true); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("cycle accepted: %v", err)
	}
	base.DependsOn, base.Done = nil, true
	base = save(base)
	if get(verify.ID).Blocked || !get(deploy.ID).Blocked {
		t.Fatal("completion did not unlock exactly its immediate dependent")
	}
	verify.Done = true
	verify = save(verify)
	if get(deploy.ID).Blocked {
		t.Fatal("second completion did not unlock deploy")
	}
	if err := knowledge.Delete(ctx, scope, verify.ID, verify.Revision); err != nil {
		t.Fatal(err)
	}
	if got := get(deploy.ID); len(got.DependsOn) != 0 || got.Revision <= deploy.Revision {
		t.Fatalf("dependent after deletion = %+v", got)
	}
	if _, err := knowledge.Save(ctx, scope, deploy, false); !errors.Is(err, appknowledge.ErrProjectEntryChanged) {
		t.Fatalf("stale edit after cleanup = %v", err)
	}
	if err := knowledge.Delete(ctx, scope, plan.ID, plan.Revision); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{base.ID, deploy.ID, note.ID, smoke.ID} {
		got := get(id)
		if got.PlanID != "" || len(got.DependsOn) != 0 || got.Blocked {
			t.Fatalf("entry after deleting the plan = %+v", got)
		}
	}
}

func TestConcurrentProjectEditsCannotCommitCycle(t *testing.T) {
	ctx := t.Context()
	store := openTest(t)
	knowledge := appknowledge.NewProjectKnowledge(store.ProjectKnowledge(), func(_ context.Context, folder string) (string, error) {
		return folder, nil
	}, fsys.Reader{}, time.Now)
	scope, err := knowledge.Resolve(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	newEntry := func(kind domain.ProjectEntryKind, title, plan string) domain.ProjectEntry {
		t.Helper()
		got, err := knowledge.Save(ctx, scope, domain.ProjectEntry{Kind: kind, Title: title, PlanID: plan}, false)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	plan := newEntry(domain.ProjectPlan, "Release", "")
	first, second := newEntry(domain.ProjectTodo, "First", plan.ID), newEntry(domain.ProjectTodo, "Second", plan.ID)
	first.DependsOn, second.DependsOn = []string{second.ID}, []string{first.ID}
	start, results := make(chan struct{}), make(chan error, 2)
	for _, entry := range []domain.ProjectEntry{first, second} {
		go func() {
			<-start
			_, err := knowledge.Save(ctx, scope, entry, true)
			results <- err
		}()
	}
	close(start)
	ok, rejected := 0, 0
	for range 2 {
		switch err := <-results; {
		case err == nil:
			ok++
		case errors.Is(err, domain.ErrInvalidProjectEntry):
			rejected++
		default:
			t.Fatalf("unexpected conflict error: %v", err)
		}
	}
	if ok != 1 || rejected != 1 {
		t.Fatalf("committed %d, rejected %d", ok, rejected)
	}
}

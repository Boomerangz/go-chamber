package app

import (
	"context"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// A session restored as it was saved is neither saved nor announced again,
// worktree or not.
func TestRestoreLeavesUnchangedWorktreeSessionsAlone(t *testing.T) {
	m, repo, bus, _, _ := newTestManager(t)
	ctx := context.Background()
	_ = repo.Save(ctx, domain.SessionSnapshot{ID: "wt", Agent: domain.AgentClaude, Cwd: "/wt/a", NativeID: "n",
		Status: domain.StatusDetached, Worktree: &domain.Worktree{Repo: "/src", Path: "/wt/a", Branch: "chamber/a", Base: "b"}})
	saves := 0
	repo.mu.Lock()
	repo.onSave = func(domain.SessionSnapshot) { saves++ }
	repo.mu.Unlock()
	if _, err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if saves != 0 || len(bus.snapshot()) != 0 {
		t.Fatalf("saves = %d, events = %+v", saves, bus.snapshot())
	}
}

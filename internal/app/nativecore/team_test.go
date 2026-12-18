package nativecore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type memTeamRepo struct {
	mu     sync.Mutex
	nextID map[domain.SessionID]int
	tasks  map[domain.SessionID][]domain.TeamTask
}

func newMemTeamRepo() *memTeamRepo {
	return &memTeamRepo{
		nextID: map[domain.SessionID]int{},
		tasks:  map[domain.SessionID][]domain.TeamTask{},
	}
}

func (r *memTeamRepo) Board(_ context.Context, root domain.SessionID) ([]domain.TeamTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.TeamTask(nil), r.tasks[root]...), nil
}

func (r *memTeamRepo) CreateTask(_ context.Context, root domain.SessionID, build func(domain.TeamTaskID, []domain.TeamTask) (domain.TeamTask, error)) (domain.TeamTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.nextID[root]
	if n == 0 {
		n = 1
	}
	t, err := build(domain.FormatTeamTaskID(n), append([]domain.TeamTask(nil), r.tasks[root]...))
	if err != nil {
		return domain.TeamTask{}, err
	}
	r.nextID[root] = n + 1
	r.tasks[root] = append(r.tasks[root], t)
	return t, nil
}

func (r *memTeamRepo) UpdateTask(_ context.Context, root domain.SessionID, id domain.TeamTaskID, expectedRevision int64, mutate func(domain.TeamTask, []domain.TeamTask) (domain.TeamTask, error)) (domain.TeamTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.tasks[root]
	idx := -1
	for i := range list {
		if list[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return domain.TeamTask{}, ErrTeamTaskNotFound
	}
	if list[idx].Revision != expectedRevision {
		return domain.TeamTask{}, fmt.Errorf("%w: latest revision is %d", ErrTeamTaskStale, list[idx].Revision)
	}
	next, err := mutate(list[idx], append([]domain.TeamTask(nil), list...))
	if err != nil {
		return domain.TeamTask{}, err
	}
	list[idx] = next
	return next, nil
}

type fakeTeamSessions map[domain.SessionID]domain.SessionSnapshot

func (f fakeTeamSessions) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

type recordingTeamBus struct {
	mu     sync.Mutex
	events []domain.Event
}

func (b *recordingTeamBus) Publish(e domain.Event) domain.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.events = append(b.events, e)
	return e
}

func TestTeamBoardsLifecycleAndCAS(t *testing.T) {
	ctx := context.Background()
	sessions := fakeTeamSessions{
		"root":     {ID: "root", Agent: domain.AgentNative, Cwd: "/w", Title: "Root"},
		"child1":   {ID: "child1", Agent: domain.AgentNative, Cwd: "/w", ParentID: "root", Title: "Worker 1"},
		"grand1":   {ID: "grand1", Agent: domain.AgentNative, Cwd: "/w", ParentID: "child1", Title: "Grand 1"},
		"other":    {ID: "other", Agent: domain.AgentNative, Cwd: "/w", Title: "Other Root"},
		"external": {ID: "external", Agent: domain.AgentClaude, Cwd: "/w", ParentID: "root", Title: "Claude Child"},
		"archived": {ID: "archived", Agent: domain.AgentNative, Cwd: "/w", ParentID: "root", ArchivedAt: time.Now()},
	}
	bus := &recordingTeamBus{}
	boards := NewTeamBoards(newMemTeamRepo(), sessions, bus, func() time.Time { return time.Unix(1700000000, 0).UTC() })

	// Empty board returns non-nil slice
	empty, err := boards.Board(ctx, "root")
	if err != nil || empty.RootID != "root" || empty.Tasks == nil || len(empty.Tasks) != 0 {
		t.Fatalf("empty board = %+v, err=%v", empty, err)
	}

	// External / archived sessions cannot access the board
	if _, err := boards.Board(ctx, "external"); !errors.Is(err, ErrTeamUnauthorized) {
		t.Fatalf("external err = %v", err)
	}
	if _, err := boards.Board(ctx, "archived"); !errors.Is(err, ErrTeamUnauthorized) {
		t.Fatalf("archived err = %v", err)
	}

	// Create tasks with dependencies and overlapping writeScopes
	t1, err := boards.Create(ctx, "root", TeamCreateInput{Subject: "Core", WriteScopes: []string{"internal/app"}})
	if err != nil || t1.ID != "task-1" || !t1.Ready || t1.Blocked {
		t.Fatalf("t1 = %+v, err=%v", t1, err)
	}
	t2, err := boards.Create(ctx, "child1", TeamCreateInput{Subject: "Follow-up", BlockedBy: []domain.TeamTaskID{"task-1"}, WriteScopes: []string{"internal/app/team.go"}})
	if err != nil || t2.ID != "task-2" || !t2.Blocked || t2.Ready {
		t.Fatalf("t2 = %+v, err=%v", t2, err)
	}

	// Blocked task cannot be claimed
	if _, err := boards.Update(ctx, "grand1", TeamUpdateInput{ID: "task-2", ExpectedRevision: 1, Action: "claim"}); !errors.Is(err, ErrTeamTaskBlocked) {
		t.Fatalf("blocked claim err = %v", err)
	}

	// Child1 claims task-1; concurrent/stale claim fails with ErrTeamTaskStale
	claimed, err := boards.Update(ctx, "child1", TeamUpdateInput{ID: "task-1", ExpectedRevision: 1, Action: "claim"})
	if err != nil || claimed.OwnerID != "child1" || claimed.OwnerName != "Worker 1" || claimed.Revision != 2 {
		t.Fatalf("claimed = %+v, err=%v", claimed, err)
	}
	if _, err := boards.Update(ctx, "grand1", TeamUpdateInput{ID: "task-1", ExpectedRevision: 1, Action: "claim"}); !errors.Is(err, ErrTeamTaskStale) {
		t.Fatalf("stale err = %v", err)
	}

	// Overlapping writeScope warning appears on task-2 while task-1 is in_progress
	t2View, err := boards.Get(ctx, "grand1", "task-2")
	if err != nil || len(t2View.WriteScopeWarnings) == 0 {
		t.Fatalf("expected writeScope warning on t2View: %+v, err=%v", t2View, err)
	}

	// Non-owner non-root cannot complete or edit or release or assign
	if _, err := boards.Update(ctx, "grand1", TeamUpdateInput{ID: "task-1", ExpectedRevision: 2, Action: "complete"}); !errors.Is(err, ErrTeamUnauthorized) {
		t.Fatalf("unauthorized complete err = %v", err)
	}
	leadOwner := "grand1"
	if _, err := boards.Update(ctx, "child1", TeamUpdateInput{ID: "task-2", ExpectedRevision: 1, Action: "assign", Owner: &leadOwner}); !errors.Is(err, ErrTeamUnauthorized) {
		t.Fatalf("unauthorized assign err = %v", err)
	}

	// Child1 edits & completes task-1
	newSub := "Core updated"
	edited, err := boards.Update(ctx, "child1", TeamUpdateInput{ID: "task-1", ExpectedRevision: 2, Action: "edit", Subject: &newSub})
	if err != nil || edited.Subject != "Core updated" || edited.Revision != 3 {
		t.Fatalf("edited = %+v, err=%v", edited, err)
	}
	completed, err := boards.Update(ctx, "child1", TeamUpdateInput{ID: "task-1", ExpectedRevision: 3, Action: "complete"})
	if err != nil || completed.Status != domain.TeamTaskCompleted || completed.OwnerID != "child1" {
		t.Fatalf("completed = %+v, err=%v", completed, err)
	}

	// Now task-2 is ready; root assigns it to grand1, then releases, then deletes
	assigned, err := boards.Update(ctx, "root", TeamUpdateInput{ID: "task-2", ExpectedRevision: 1, Action: "assign", Owner: &leadOwner})
	if err != nil || assigned.OwnerID != "grand1" || assigned.Status != domain.TeamTaskInProgress {
		t.Fatalf("assigned = %+v, err=%v", assigned, err)
	}
	// Assigning to member of another tree fails
	otherOwner := "other"
	if _, err := boards.Update(ctx, "root", TeamUpdateInput{ID: "task-2", ExpectedRevision: 2, Action: "assign", Owner: &otherOwner}); !errors.Is(err, ErrTeamInvalid) {
		t.Fatalf("cross-tree assign err = %v", err)
	}

	released, err := boards.Update(ctx, "grand1", TeamUpdateInput{ID: "task-2", ExpectedRevision: 2, Action: "release"})
	if err != nil || released.Status != domain.TeamTaskPending || released.OwnerID != "" {
		t.Fatalf("released = %+v, err=%v", released, err)
	}

	// Root reopens task-1
	reopened, err := boards.Update(ctx, "root", TeamUpdateInput{ID: "task-1", ExpectedRevision: 4, Action: "reopen"})
	if err != nil || reopened.Status != domain.TeamTaskPending || reopened.OwnerID != "" {
		t.Fatalf("reopened = %+v, err=%v", reopened, err)
	}

	// Delete task-2 -> hidden in List/Board, visible in Get as tombstone
	deleted, err := boards.Update(ctx, "root", TeamUpdateInput{ID: "task-2", ExpectedRevision: 3, Action: "delete"})
	if err != nil || deleted.Status != domain.TeamTaskDeleted {
		t.Fatalf("deleted = %+v, err=%v", deleted, err)
	}
	list, err := boards.List(ctx, "child1", TeamListFilter{Unowned: true})
	if err != nil || len(list) != 1 || list[0].ID != "task-1" {
		t.Fatalf("list = %+v, err=%v", list, err)
	}
	tombstone, err := boards.Get(ctx, "root", "task-2")
	if err != nil || tombstone.Status != domain.TeamTaskDeleted {
		t.Fatalf("tombstone = %+v, err=%v", tombstone, err)
	}

	// Check events published on root with valid payloads
	if len(bus.events) == 0 {
		t.Fatal("expected team.task events")
	}
	for _, ev := range bus.events {
		if ev.SessionID != "root" || ev.Type != domain.EventTeamTask || ev.Valid() != nil {
			t.Fatalf("invalid event published: %+v", ev)
		}
	}
}

func TestTeamBoardsConcurrentClaimRace(t *testing.T) {
	ctx := context.Background()
	sessions := fakeTeamSessions{
		"root": {ID: "root", Agent: domain.AgentNative, Cwd: "/w"},
		"c1":   {ID: "c1", Agent: domain.AgentNative, Cwd: "/w", ParentID: "root"},
		"c2":   {ID: "c2", Agent: domain.AgentNative, Cwd: "/w", ParentID: "root"},
	}
	boards := NewTeamBoards(newMemTeamRepo(), sessions, nil, nil)
	_, err := boards.Create(ctx, "root", TeamCreateInput{Subject: "Race task"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, who := range []domain.SessionID{"c1", "c2"} {
		wg.Add(1)
		go func(idx int, id domain.SessionID) {
			defer wg.Done()
			_, errs[idx] = boards.Update(ctx, id, TeamUpdateInput{ID: "task-1", ExpectedRevision: 1, Action: "claim"})
		}(i, who)
	}
	wg.Wait()
	succeeded := 0
	stale := 0
	for _, e := range errs {
		if e == nil {
			succeeded++
		} else if errors.Is(e, ErrTeamTaskStale) {
			stale++
		}
	}
	if succeeded != 1 || stale != 1 {
		t.Fatalf("expected 1 winner and 1 stale, got errs=%v", errs)
	}
}

func TestTeamBoardsWordSubagentOwnerCaseInsensitive(t *testing.T) {
	ctx := context.Background()
	sessions := fakeTeamSessions{
		"root":         {ID: "root", Agent: domain.AgentNative, Cwd: "/w"},
		"amber-falcon": {ID: "amber-falcon", Agent: domain.AgentNative, Cwd: "/w", ParentID: "root"},
	}
	boards := NewTeamBoards(newMemTeamRepo(), sessions, nil, nil)
	if _, err := boards.Create(ctx, "root", TeamCreateInput{Subject: "Audit"}); err != nil {
		t.Fatal(err)
	}
	owner := "Amber-Falcon"
	assigned, err := boards.Update(ctx, "root", TeamUpdateInput{
		ID:               "task-1",
		ExpectedRevision: 1,
		Action:           "assign",
		Owner:            &owner,
	})
	if err != nil {
		t.Fatalf("assign case-folded word name failed: %v", err)
	}
	if assigned.OwnerID != "amber-falcon" || assigned.OwnerName != "amber-falcon" {
		t.Fatalf("assigned owner = (%q, %q), want (amber-falcon, amber-falcon)", assigned.OwnerID, assigned.OwnerName)
	}
	filtered, err := boards.List(ctx, "root", TeamListFilter{Owner: "AMBER-FALCON"})
	if err != nil || len(filtered) != 1 || filtered[0].ID != "task-1" {
		t.Fatalf("list by case-folded owner = %+v, err=%v", filtered, err)
	}
}

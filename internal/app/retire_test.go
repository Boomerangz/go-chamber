package app

import (
	"context"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// idleWithBackground leaves a session idle after a turn whose subagent
// keeps running in the background.
func idleWithBackground(t *testing.T, m *Manager, rt *fakeRuntime, id domain.SessionID) {
	t.Helper()
	if err := m.SendMessage(context.Background(), id, "go"); err != nil {
		t.Fatal(err)
	}
	bg := itemEvent(id, "bg", domain.ItemSubagent, domain.ItemStreaming)
	bg.Item.OutlivesTurn = true
	rt.events <- bg
	rt.events <- domain.Event{SessionID: id, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "ok"}}
	eventually(t, "idle", func() bool { return currentStatus(m, id) == domain.StatusIdle })
}

// Restarting the agent (a model it can't switch live) ends what the old
// process left open: its requests can't be answered any more.
func TestRetireClosesRequestsTheRuntimeLeft(t *testing.T) {
	m, _, bus, factory, _ := newTestManager(t)
	t.Cleanup(m.Close)
	ctx := context.Background()
	snap := createClaude(t, m)
	rt := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{rt}
	if err := m.SendMessage(ctx, snap.ID, "go"); err != nil {
		t.Fatal(err)
	}
	rt.events <- domain.Event{SessionID: snap.ID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "ok"}}
	eventually(t, "idle", func() bool { return currentStatus(m, snap.ID) == domain.StatusIdle })
	rt.events <- requestEvent(snap.ID, "r1")
	eventually(t, "pending request", func() bool { return len(m.PendingRequests(ctx)) == 1 })

	if _, err := m.SetModel(ctx, snap.ID, "opus", ""); err != nil {
		t.Fatal(err)
	}
	if got := m.PendingRequests(ctx); len(got) != 0 {
		t.Fatalf("pending after restart: %+v", got)
	}
	eventually(t, "request stale", func() bool {
		for _, ev := range bus.snapshot() {
			if ev.Type == domain.EventRequestResolved && ev.Request.ID == "r1" && ev.Request.State == domain.RequestStale {
				return true
			}
		}
		return false
	})
	eventually(t, "runtime closed", rt.isClosed)
}

// A model change waits for background work: the old process keeps running
// what it started until that work ends.
func TestModelRestartWaitsForBackgroundWork(t *testing.T) {
	m, _, _, factory, _ := newTestManager(t)
	t.Cleanup(m.Close)
	ctx := context.Background()
	snap := createClaude(t, m)
	rt := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{rt}
	idleWithBackground(t, m, rt, snap.ID)
	if _, err := m.SetModel(ctx, snap.ID, "opus", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	if rt.isClosed() {
		t.Fatal("restart closed background work")
	}
}

// An idle Claude whose subagent still works in the background is not
// closed under it; it is once the work is done.
func TestIdleTimeoutSparesBackgroundWork(t *testing.T) {
	m, _, factory := newIdleManager(t, 10*time.Millisecond)
	t.Cleanup(m.Close)
	snap := createClaude(t, m)
	rt := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{rt}
	idleWithBackground(t, m, rt, snap.ID)
	time.Sleep(60 * time.Millisecond)
	if rt.isClosed() {
		t.Fatal("closed with background work running")
	}
	rt.events <- itemEvent(snap.ID, "bg", domain.ItemSubagent, domain.ItemCompleted)
	eventually(t, "closed once idle", rt.isClosed)
}

package app

import (
	"context"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// A turn the agent reports starting on its own (opencode picked up in the
// middle of one) makes the session running: it can't be deleted under the
// agent, and steering joins that turn instead of starting another.
func TestAgentStartedTurnRunsTheSession(t *testing.T) {
	m, repo, bus, factory, _ := newTestManager(t)
	t.Cleanup(m.Close)
	ctx := context.Background()
	snap, err := m.CreateSession(ctx, domain.AgentOpenCode, "/p")
	if err != nil {
		t.Fatal(err)
	}
	rt := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{rt}
	if err := m.SendMessage(ctx, snap.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	rt.events <- domain.Event{SessionID: snap.ID, Type: domain.EventTurnEnded}
	eventually(t, "idle", func() bool { return currentStatus(m, snap.ID) == domain.StatusIdle })

	rt.events <- domain.Event{SessionID: snap.ID, Type: domain.EventTurnStarted}
	eventually(t, "running", func() bool { return currentStatus(m, snap.ID) == domain.StatusRunning })
	eventually(t, "running saved", func() bool {
		got, _ := repo.Get(ctx, snap.ID)
		return got.Status == domain.StatusRunning
	})
	eventually(t, "running announced", func() bool {
		for _, ev := range bus.snapshot() {
			// The turn-started event itself carries the running session.
			if ev.Session != nil && ev.Session.Status == domain.StatusRunning {
				return true
			}
		}
		return false
	})
	if err := m.Steer(ctx, snap.ID, "more"); err != nil {
		t.Fatal(err)
	}
	if sent := rt.sentMessages(); len(sent) != 1 {
		t.Fatalf("steering started a turn: %+v", sent)
	}
	rt.events <- domain.Event{SessionID: snap.ID, Type: domain.EventTurnEnded}
	eventually(t, "idle again", func() bool { return currentStatus(m, snap.ID) == domain.StatusIdle })
}

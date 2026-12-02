package app

import (
	"context"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// A limit interrupts the session at once, but the agent's turn is still
// winding down: a message sent before it ends goes to a fresh agent, so
// the old turn's late end can't end the new one.
func TestQuotaCutTurnDoesNotEndTheNextOne(t *testing.T) {
	m, _, _, factory, snap := newQuotaManager(t)
	t.Cleanup(m.Close)
	old := newFakeRuntime("n1")
	startWith(t, m, factory, snap.ID, old)
	quotaStop(t, m, old, snap.ID, time.Now().Add(time.Hour))

	fresh := newFakeRuntime("n1")
	factory.next = fresh
	if err := m.SendMessage(context.Background(), snap.ID, "continue"); err != nil {
		t.Fatal(err)
	}
	if !sent(fresh, "continue") {
		t.Fatal("the new turn went to the agent still finishing the cut one")
	}
	// The old agent, and the end of its turn with it, is gone.
	eventually(t, "old agent closed", old.isClosed)
	if got := currentStatus(m, snap.ID); got != domain.StatusRunning {
		t.Fatalf("status = %s", got)
	}
}

// Once the cut turn has ended, the agent takes the next message itself.
func TestQuotaCutTurnThatEndedKeepsTheAgent(t *testing.T) {
	m, _, _, factory, snap := newQuotaManager(t)
	t.Cleanup(m.Close)
	rt := newFakeRuntime("n1")
	startWith(t, m, factory, snap.ID, rt)
	quotaStop(t, m, rt, snap.ID, time.Now().Add(time.Hour))
	rt.events <- domain.Event{SessionID: snap.ID, Type: domain.EventTurnEnded}
	eventually(t, "turn end handled", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return !m.quotaCut[snap.ID]
	})
	if err := m.SendMessage(context.Background(), snap.ID, "continue"); err != nil {
		t.Fatal(err)
	}
	if !sent(rt, "continue") || len(factory.requests()) != 1 {
		t.Fatal("agent restarted needlessly")
	}
}

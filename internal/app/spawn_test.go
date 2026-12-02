package app

import (
	"context"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// gatedFactory holds passive (subagent) starts until released.
type gatedFactory struct {
	*fakeFactory
	release chan struct{}
}

func (f *gatedFactory) Start(ctx context.Context, req StartRequest) (AgentRuntime, error) {
	if req.Passive {
		<-f.release
	}
	return f.fakeFactory.Start(ctx, req)
}

// Starting a subagent's thread, which may take a while, does not hold up
// the parent's own events.
func TestSlowSubagentStartDoesNotStallTheParent(t *testing.T) {
	repo, bus, ids := newMemRepo(), newFakeBus(), &counter{}
	factory := &gatedFactory{fakeFactory: &fakeFactory{}, release: make(chan struct{})}
	m := NewManager(ManagerConfig{Repo: repo, Runtimes: factory, Bus: bus, NewID: ids.next})
	t.Cleanup(m.Close)
	defer close(factory.release)
	ctx := context.Background()
	snap, err := m.CreateSession(ctx, domain.AgentCodex, "/p")
	if err != nil {
		t.Fatal(err)
	}
	parent := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{parent, newFakeRuntime("child-thread")}
	if err := m.SendMessage(ctx, snap.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	parent.events <- domain.Event{SessionID: snap.ID, Type: domain.EventSubagentSpawned,
		Subagent: &domain.SubagentSpawn{ThreadID: "child-thread"}}
	parent.events <- domain.Event{SessionID: snap.ID, Type: domain.EventTurnEnded}
	eventually(t, "parent turn ended", func() bool { return currentStatus(m, snap.ID) == domain.StatusIdle })
}

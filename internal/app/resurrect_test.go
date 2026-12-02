package app

import (
	"context"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// blockingTitler names a session only once released.
type blockingTitler struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingTitler) Title(context.Context, string, string) (string, error) {
	close(b.started)
	<-b.release
	return "Late name", nil
}

func TestDeletedSessionIsNotSavedBackByLateTitle(t *testing.T) {
	titler := &blockingTitler{started: make(chan struct{}), release: make(chan struct{})}
	repo, bus, factory, ids := newMemRepo(), newFakeBus(), &fakeFactory{}, &counter{}
	m := NewManager(ManagerConfig{
		Repo: repo, Runtimes: factory, Bus: bus, Eraser: repo, NewID: ids.next,
		Titlers: map[domain.AgentKind]Titler{domain.AgentClaude: titler},
	})
	t.Cleanup(m.Close)
	rt := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{rt}
	ctx := context.Background()
	snap := createClaude(t, m)
	if err := m.SendMessage(ctx, snap.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	rt.events <- domain.Event{SessionID: snap.ID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "hi"}}
	<-titler.started
	eventually(t, "idle", func() bool {
		got, _ := m.GetSession(ctx, snap.ID)
		return got.Status == domain.StatusIdle
	})
	if err := m.DeleteSession(ctx, snap.ID); err != nil {
		t.Fatal(err)
	}
	close(titler.release)
	time.Sleep(50 * time.Millisecond)
	if _, err := repo.Get(ctx, snap.ID); err == nil {
		t.Fatal("deleted session saved back")
	}
	for _, ev := range bus.snapshot() {
		if ev.Type == domain.EventSessionState && ev.Session != nil && ev.Session.Title == "Late name" {
			t.Fatal("deleted session announced again")
		}
	}
}

func TestDeletedSessionIsNotReloadedBeforeErase(t *testing.T) {
	m, _, _, _ := newArchiveManager(t)
	ctx := context.Background()
	snap := createClaude(t, m)
	m.mu.Lock()
	m.forget(m.sessions[snap.ID])
	m.mu.Unlock()
	// The record is still there until erased; a late caller must not
	// bring it back into memory and save it.
	if _, err := m.MarkSeen(ctx, snap.ID, ""); err == nil {
		t.Fatal("forgotten session marked seen")
	}
}

// Deleting a session leaves nothing of it in the manager's maps.
func TestDeleteForgetsEverythingAboutTheSession(t *testing.T) {
	m, _, _, factory := newArchiveManager(t)
	ctx := context.Background()
	snap := createClaude(t, m)
	rt := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{rt}
	if err := m.SendMessage(ctx, snap.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if err := m.Interrupt(ctx, snap.ID); err != nil {
		t.Fatal(err)
	}
	rt.events <- domain.Event{SessionID: snap.ID, Type: domain.EventTurnEnded}
	eventually(t, "idle", func() bool { return currentStatus(m, snap.ID) == domain.StatusIdle })
	m.mu.Lock()
	m.stopping[snap.ID] = true // a stop that raced the end
	m.restart[snap.ID] = true
	m.mu.Unlock()
	if err := m.DeleteSession(ctx, snap.ID); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.answering[snap.ID] != nil || m.stopping[snap.ID] || m.restart[snap.ID] {
		t.Fatalf("left behind: answering=%v stopping=%v restart=%v",
			m.answering[snap.ID] != nil, m.stopping[snap.ID], m.restart[snap.ID])
	}
}

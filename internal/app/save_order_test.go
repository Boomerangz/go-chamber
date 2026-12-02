package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// A use case that snapshotted the session before a turn ended must not
// write that older state over the newer one the turn's end saved.
func TestSlowSaveDoesNotOverwriteNewerState(t *testing.T) {
	m, repo, bus, factory, _ := newTestManager(t)
	t.Cleanup(m.Close)
	rt := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{rt}
	ctx := context.Background()
	snap := createClaude(t, m)
	if err := m.SendMessage(ctx, snap.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var blocked atomic.Bool
	repo.mu.Lock()
	repo.onSave = func(s domain.SessionSnapshot) {
		if s.Seen.Item == "look" && blocked.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
	}
	repo.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := m.MarkSeen(ctx, snap.ID, "look")
		done <- err
	}()
	<-entered
	rt.events <- domain.Event{SessionID: snap.ID, Type: domain.EventTurnEnded}
	eventually(t, "turn end", func() bool {
		got, _ := m.GetSession(ctx, snap.ID)
		return got.Status == domain.StatusIdle
	})
	// Give the turn's own save its chance to land first.
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) && !announcedIdle(bus, snap.ID) {
		time.Sleep(2 * time.Millisecond)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	eventually(t, "idle saved", func() bool {
		got, _ := repo.Get(ctx, snap.ID)
		return got.Status == domain.StatusIdle
	})
}

func announcedIdle(bus *fakeBus, id domain.SessionID) bool {
	for _, ev := range bus.snapshot() {
		if ev.SessionID == id && ev.Type == domain.EventSessionState && ev.Session.Status == domain.StatusIdle {
			return true
		}
	}
	return false
}

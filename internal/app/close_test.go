package app

import (
	"context"
	"errors"
	"testing"
	"time"
)

// After Close (the server shutting down) nothing starts an agent again.
func TestClosedManagerStartsNoAgent(t *testing.T) {
	m, _, _, factory, _ := newTestManager(t)
	snap := createClaude(t, m)
	factory.runtimes = []*fakeRuntime{newFakeRuntime("n1")}
	m.Close()
	if err := m.SendMessage(context.Background(), snap.ID, "hi"); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("send after close: err = %v", err)
	}
	m.armAutoContinue(snap.ID, true, time.Now())
	time.Sleep(20 * time.Millisecond)
	if n := len(factory.requests()); n != 0 {
		t.Fatalf("%d agents started after close", n)
	}
}

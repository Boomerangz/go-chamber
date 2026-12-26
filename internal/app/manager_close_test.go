package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/igorzygin/dsx/internal/domain"
)

type blockingCloseRT struct {
	AgentRuntime
	entered chan struct{}
	release chan struct{}
	done    atomic.Bool
}

func (r *blockingCloseRT) Close() error {
	close(r.entered)
	<-r.release
	r.done.Store(true)
	return nil
}

type cancelingTitler struct {
	entered     chan struct{}
	ctxCanceled atomic.Bool
}

func (t *cancelingTitler) Title(ctx context.Context, _, _ string) (string, error) {
	close(t.entered)
	<-ctx.Done()
	t.ctxCanceled.Store(true)
	return "", ctx.Err()
}

func TestManagerCloseWaitsForRetiredRuntime(t *testing.T) {
	m := NewManager(ManagerConfig{Repo: newMemRepo()})
	s, err := domain.NewSession("s1", domain.AgentClaude, "/tmp")
	if err != nil {
		t.Fatal(err)
	}
	rt := &blockingCloseRT{entered: make(chan struct{}), release: make(chan struct{})}
	m.mu.Lock()
	m.sessions[s.ID()] = s
	m.runtimes[s.ID()] = rt
	m.mu.Unlock()

	m.retire(s)
	select {
	case <-rt.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("retired runtime Close did not start")
	}

	closed := make(chan struct{})
	go func() {
		m.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Manager.Close() returned while retired runtime Close was still running")
	case <-time.After(50 * time.Millisecond):
	}
	close(rt.release)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Manager.Close() did not return after retired runtime finished")
	}
	if !rt.done.Load() {
		t.Fatal("retired runtime Close did not complete")
	}
}

func TestManagerCloseCancelsAndWaitsForTitleGeneration(t *testing.T) {
	titler := &cancelingTitler{entered: make(chan struct{})}
	m := NewManager(ManagerConfig{
		Repo:    newMemRepo(),
		Titlers: map[domain.AgentKind]Titler{domain.AgentClaude: titler},
	})
	s, err := domain.NewSession("s2", domain.AgentClaude, "/tmp")
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.sessions[s.ID()] = s
	m.titleSeed[s.ID()] = "hello world"
	m.mu.Unlock()

	m.nameFromTurn(s, nil, &domain.TurnResult{Text: "reply"})
	select {
	case <-titler.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("titler did not start")
	}

	closed := make(chan struct{})
	go func() {
		m.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Manager.Close() did not finish after canceling titler")
	}
	if !titler.ctxCanceled.Load() {
		t.Fatal("title generation context was not canceled on Manager.Close()")
	}
}

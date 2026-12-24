package app

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// modeRuntime is a runtime that can switch the permission mode live.
type modeRuntime struct {
	*fakeRuntime
	mu    sync.Mutex
	modes []string
	err   error
}

func (r *modeRuntime) SetPermissionMode(_ context.Context, mode string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.modes = append(r.modes, mode)
	return r.err
}

func (r *modeRuntime) calls() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.modes...)
}

func TestSetPermissionModeIsSavedPublishedAndUsedOnStart(t *testing.T) {
	m, repo, bus, factory, _ := newTestManager(t)
	snap := createClaude(t, m)
	ctx := context.Background()
	got, err := m.SetPermissionMode(ctx, snap.ID, "plan")
	if err != nil || got.PermissionMode != "plan" {
		t.Fatalf("SetPermissionMode = %+v, %v", got, err)
	}
	if stored, _ := repo.Get(ctx, snap.ID); stored.PermissionMode != "plan" {
		t.Fatalf("stored = %+v", stored)
	}
	if last := bus.snapshot(); last[len(last)-1].Session.PermissionMode != "plan" {
		t.Fatalf("last event = %+v", last[len(last)-1])
	}
	factory.runtimes = []*fakeRuntime{newFakeRuntime("n1")}
	if err := m.SendMessage(ctx, snap.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if req := factory.requests()[0]; req.PermissionMode != "plan" {
		t.Fatalf("start request = %+v", req)
	}
}

func TestSetPermissionModeRejectsModesOfAnotherAgent(t *testing.T) {
	m, _, _, _, _ := newTestManager(t)
	snap := createClaude(t, m)
	if _, err := m.SetPermissionMode(context.Background(), snap.ID, "full-access"); !errors.Is(err, domain.ErrInvalidPermissionMode) {
		t.Fatalf("err = %v", err)
	}
	if _, err := m.SetPermissionMode(context.Background(), "nope", "plan"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("unknown session err = %v", err)
	}
}

func TestSetPermissionModeSwitchesLive(t *testing.T) {
	m, _, _, factory, _ := newTestManager(t)
	snap := createClaude(t, m)
	rt := &modeRuntime{fakeRuntime: newFakeRuntime("n1")}
	startWith(t, m, factory, snap.ID, rt)
	if _, err := m.SetPermissionMode(context.Background(), snap.ID, "acceptEdits"); err != nil {
		t.Fatal(err)
	}
	if calls := rt.calls(); len(calls) != 1 || calls[0] != "acceptEdits" {
		t.Fatalf("calls = %v", calls)
	}
	if rt.isClosed() {
		t.Fatal("runtime restarted although it switched live")
	}
}

func TestSetPermissionModeKeepsTheOldModeWhenTheAgentRefuses(t *testing.T) {
	m, _, _, factory, _ := newTestManager(t)
	snap := createClaude(t, m)
	boom := errors.New("refused")
	startWith(t, m, factory, snap.ID, &modeRuntime{fakeRuntime: newFakeRuntime("n1"), err: boom})
	if _, err := m.SetPermissionMode(context.Background(), snap.ID, "plan"); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if s, _ := m.GetSession(context.Background(), snap.ID); s.PermissionMode != "" {
		t.Fatalf("mode = %q after a refused switch", s.PermissionMode)
	}
}

func TestSetPermissionModeRestartsARuntimeThatCannotSwitch(t *testing.T) {
	m, _, _, factory, _ := newTestManager(t)
	snap := createClaude(t, m)
	first := &modeRuntime{fakeRuntime: newFakeRuntime("n1"), err: ErrRestartRequired}
	startWith(t, m, factory, snap.ID, first)
	endTurn(t, m, first.fakeRuntime, snap.ID)

	if _, err := m.SetPermissionMode(context.Background(), snap.ID, "bypassPermissions"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "idle runtime closed", first.isClosed)
	startWith(t, m, factory, snap.ID, newFakeRuntime("n1"))
	reqs := factory.requests()
	if last := reqs[len(reqs)-1]; last.NativeID != "n1" || last.PermissionMode != "bypassPermissions" {
		t.Fatalf("restart request = %+v", last)
	}
}

func TestAntigravityPermissionRestartResumesInBothDirections(t *testing.T) {
	m, repo, _, factory, _ := newTestManager(t)
	ctx := context.Background()
	snap, err := m.CreateSession(ctx, domain.AgentAntigravity, "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	first := &modeRuntime{fakeRuntime: newFakeRuntime("n1"), err: ErrRestartRequired}
	startWith(t, m, factory, snap.ID, first)
	endTurn(t, m, first.fakeRuntime, snap.ID)
	for _, mode := range []string{"full-access", ""} {
		if _, err := m.SetPermissionMode(ctx, snap.ID, mode); err != nil {
			t.Fatal(err)
		}
		eventually(t, "idle runtime closed", first.isClosed)
		stored, err := repo.Get(ctx, snap.ID)
		if err != nil || stored.PermissionMode != mode {
			t.Fatalf("stored = %+v, %v", stored, err)
		}
		resumed := &modeRuntime{fakeRuntime: newFakeRuntime("n1"), err: ErrRestartRequired}
		startWith(t, m, factory, snap.ID, resumed)
		reqs := factory.requests()
		if last := reqs[len(reqs)-1]; last.NativeID != "n1" || last.PermissionMode != mode {
			t.Fatalf("restart request = %+v", last)
		}
		endTurn(t, m, resumed.fakeRuntime, snap.ID)
		first = resumed
	}
}

func TestAntigravityRejectsFullAccessDowngradeWhileBusy(t *testing.T) {
	for _, background := range []bool{false, true} {
		t.Run(map[bool]string{false: "turn", true: "background"}[background], func(t *testing.T) {
			m, repo, bus, factory, _ := newTestManager(t)
			ctx := context.Background()
			snap, err := m.CreateSession(ctx, domain.AgentAntigravity, "/tmp/proj")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.SetPermissionMode(ctx, snap.ID, "full-access"); err != nil {
				t.Fatal(err)
			}
			rt := &modeRuntime{fakeRuntime: newFakeRuntime("n1"), err: ErrRestartRequired}
			startWith(t, m, factory, snap.ID, rt)
			if background {
				n := 1
				rt.events <- domain.Event{SessionID: snap.ID, Type: domain.EventBackgroundWork, BackgroundCount: &n}
				endTurn(t, m, rt.fakeRuntime, snap.ID)
				eventually(t, "background work", func() bool { s, _ := m.GetSession(ctx, snap.ID); return s.BackgroundTasks == 1 })
			}
			before := len(bus.snapshot())
			if _, err := m.SetPermissionMode(ctx, snap.ID, "auto"); !errors.Is(err, domain.ErrSessionBusy) {
				t.Fatalf("error = %v, want session busy", err)
			}
			got, _ := m.GetSession(ctx, snap.ID)
			stored, _ := repo.Get(ctx, snap.ID)
			if got.PermissionMode != "full-access" || stored.PermissionMode != "full-access" {
				t.Fatalf("mode in memory %q, stored %q", got.PermissionMode, stored.PermissionMode)
			}
			if len(bus.snapshot()) != before {
				t.Fatal("rejected change published an event")
			}
			if rt.isClosed() {
				t.Fatal("busy runtime closed")
			}
		})
	}
}

type blockedAGYFactory struct {
	inner   RuntimeFactory
	entered chan struct{}
	release chan struct{}
}

func (f *blockedAGYFactory) Start(ctx context.Context, req StartRequest) (AgentRuntime, error) {
	close(f.entered)
	<-f.release
	return f.inner.Start(ctx, req)
}

func TestAntigravityDowngradeRacingTurnStartupDoesNotExposeLowerMode(t *testing.T) {
	m, repo, _, factory, _ := newTestManager(t)
	ctx := context.Background()
	snap, err := m.CreateSession(ctx, domain.AgentAntigravity, "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.SetPermissionMode(ctx, snap.ID, "full-access"); err != nil {
		t.Fatal(err)
	}
	rt := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{rt}
	blocked := &blockedAGYFactory{inner: factory, entered: make(chan struct{}), release: make(chan struct{})}
	m.cfg.Runtimes = blocked
	started := make(chan error, 1)
	go func() { started <- m.SendMessage(ctx, snap.ID, "hi") }()
	<-blocked.entered
	changed := make(chan error, 1)
	go func() { _, err := m.SetPermissionMode(ctx, snap.ID, "auto"); changed <- err }()
	close(blocked.release)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if err := <-changed; !errors.Is(err, domain.ErrSessionBusy) {
		t.Fatalf("downgrade error = %v", err)
	}
	got, _ := m.GetSession(ctx, snap.ID)
	stored, _ := repo.Get(ctx, snap.ID)
	if got.PermissionMode != "full-access" || stored.PermissionMode != "full-access" {
		t.Fatalf("mode in memory %q, stored %q", got.PermissionMode, stored.PermissionMode)
	}
	if rt.isClosed() {
		t.Fatal("active runtime closed")
	}
}

func TestAntigravityIdleDowngradeRacingNextTurn(t *testing.T) {
	for i := 0; i < 40; i++ {
		m, repo, _, factory, _ := newTestManager(t)
		ctx := context.Background()
		snap, err := m.CreateSession(ctx, domain.AgentAntigravity, "/tmp/proj")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = m.SetPermissionMode(ctx, snap.ID, "full-access"); err != nil {
			t.Fatal(err)
		}
		old := &modeRuntime{fakeRuntime: newFakeRuntime("n1"), err: ErrRestartRequired}
		startWith(t, m, factory, snap.ID, old)
		endTurn(t, m, old.fakeRuntime, snap.ID)
		next := newFakeRuntime("n1")
		factory.runtimes = []*fakeRuntime{next}
		gate := make(chan struct{})
		sent := make(chan error, 1)
		changed := make(chan error, 1)
		go func() { <-gate; sent <- m.SendMessage(ctx, snap.ID, "next") }()
		go func() { <-gate; _, err := m.SetPermissionMode(ctx, snap.ID, "auto"); changed <- err }()
		close(gate)
		if err := <-sent; err != nil {
			t.Fatalf("iteration %d send: %v", i, err)
		}
		changeErr := <-changed
		stored, _ := repo.Get(ctx, snap.ID)
		switch {
		case changeErr == nil:
			if stored.PermissionMode != "auto" || len(next.sentMessages()) != 1 || len(old.sentMessages()) != 1 {
				t.Fatalf("iteration %d: successful downgrade used old runtime: stored %q, old %v, new %v", i, stored.PermissionMode, old.sentMessages(), next.sentMessages())
			}
			requests := factory.requests()
			if requests[len(requests)-1].PermissionMode != "auto" {
				t.Fatalf("iteration %d: new runtime request %+v", i, requests[len(requests)-1])
			}
		case errors.Is(changeErr, domain.ErrSessionBusy):
			if stored.PermissionMode != "full-access" || len(old.sentMessages()) != 2 {
				t.Fatalf("iteration %d: rejected downgrade: stored %q, old %v", i, stored.PermissionMode, old.sentMessages())
			}
		default:
			t.Fatalf("iteration %d: downgrade error %v", i, changeErr)
		}
	}
}

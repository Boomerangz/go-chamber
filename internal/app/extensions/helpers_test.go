package extensions

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type memRepo struct {
	mu    sync.Mutex
	items map[domain.SessionID]domain.SessionSnapshot
}

func newMemRepo() *memRepo {
	return &memRepo{items: map[domain.SessionID]domain.SessionSnapshot{}}
}

func (r *memRepo) Save(_ context.Context, s domain.SessionSnapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[s.ID] = s
	return nil
}

func (r *memRepo) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.items[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func (r *memRepo) List(_ context.Context) ([]domain.SessionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.SessionSnapshot, 0, len(r.items))
	for _, s := range r.items {
		out = append(out, s)
	}
	return out, nil
}

type nopBus struct{}

func (nopBus) Publish(ev domain.Event) domain.Event { return ev }

type fakeRuntime struct {
	id     string
	events chan domain.Event
	mu     sync.Mutex
	closed bool
	once   sync.Once
}

func newFakeRuntime(id string) *fakeRuntime {
	return &fakeRuntime{id: id, events: make(chan domain.Event, 32)}
}

func (r *fakeRuntime) NativeID() string                                        { return r.id }
func (r *fakeRuntime) Events() <-chan domain.Event                             { return r.events }
func (r *fakeRuntime) Send(_ context.Context, _ domain.TurnID, _ string) error { return nil }
func (r *fakeRuntime) Steer(_ context.Context, _ string) error                 { return nil }
func (r *fakeRuntime) Interrupt(_ context.Context) error                       { return nil }
func (r *fakeRuntime) StopTask(_ context.Context, _ string) error              { return nil }
func (r *fakeRuntime) Respond(_ context.Context, _ domain.RequestID, _ app.RequestAnswer) error {
	return nil
}
func (r *fakeRuntime) Close() error {
	r.once.Do(func() {
		r.mu.Lock()
		r.closed = true
		r.mu.Unlock()
		close(r.events)
	})
	return nil
}
func (r *fakeRuntime) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

type fakeFactory struct {
	mu       sync.Mutex
	reqs     []app.StartRequest
	runtimes []*fakeRuntime
	next     *fakeRuntime
}

func (f *fakeFactory) Start(_ context.Context, req app.StartRequest) (app.AgentRuntime, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if f.next != nil {
		rt := f.next
		f.next = nil
		return rt, nil
	}
	if len(f.runtimes) > 0 {
		rt := f.runtimes[0]
		f.runtimes = f.runtimes[1:]
		return rt, nil
	}
	return newFakeRuntime("rt"), nil
}

type fakeFileLister struct {
	files []string
}

func (f *fakeFileLister) ListFiles(_ context.Context, _ string) ([]string, error) {
	return append([]string(nil), f.files...), nil
}

func (f *fakeFactory) requests() []app.StartRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]app.StartRequest(nil), f.reqs...)
}

func startWith(t *testing.T, m *app.Manager, factory *fakeFactory, id domain.SessionID, rt *fakeRuntime) {
	t.Helper()
	factory.mu.Lock()
	factory.runtimes = []*fakeRuntime{rt}
	factory.mu.Unlock()
	if err := m.SendMessage(context.Background(), id, "hello"); err != nil {
		t.Fatal(err)
	}
}

func endTurn(t *testing.T, m *app.Manager, rt *fakeRuntime, id domain.SessionID) {
	t.Helper()
	rt.events <- domain.Event{SessionID: id, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "done"}}
	eventually(t, "turn ended", func() bool {
		snap, err := m.GetSession(context.Background(), id)
		return err == nil && snap.Status == domain.StatusIdle
	})
}

func eventually(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met before timeout: %s", desc)
}

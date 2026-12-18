package multirun

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type memSessionRepo struct {
	mu       sync.Mutex
	sessions map[domain.SessionID]domain.SessionSnapshot
}

func newMemSessionRepo() *memSessionRepo {
	return &memSessionRepo{sessions: map[domain.SessionID]domain.SessionSnapshot{}}
}

func (r *memSessionRepo) Save(_ context.Context, s domain.SessionSnapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions[s.ID] = s
	return nil
}

func (r *memSessionRepo) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func (r *memSessionRepo) List(_ context.Context) ([]domain.SessionSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.SessionSnapshot, 0, len(r.sessions))
	for _, s := range r.sessions {
		out = append(out, s)
	}
	return out, nil
}

func (r *memSessionRepo) EraseSession(_ context.Context, id domain.SessionID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, id)
	return nil
}

type fakeBus struct {
	mu     sync.Mutex
	events []domain.Event
	seq    map[domain.SessionID]domain.Seq
}

func newFakeBus() *fakeBus {
	return &fakeBus{seq: map[domain.SessionID]domain.Seq{}}
}

func (b *fakeBus) Publish(ev domain.Event) domain.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq[ev.SessionID]++
	ev.Seq = b.seq[ev.SessionID]
	b.events = append(b.events, ev)
	return ev
}

func (b *fakeBus) snapshot() []domain.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]domain.Event(nil), b.events...)
}

type sentMsg struct {
	turn domain.TurnID
	text string
}

type fakeRuntime struct {
	id     string
	events chan domain.Event
	mu     sync.Mutex
	sent   []sentMsg
	once   sync.Once
}

func newFakeRuntime(id string) *fakeRuntime {
	return &fakeRuntime{id: id, events: make(chan domain.Event, 32)}
}

func (r *fakeRuntime) NativeID() string            { return r.id }
func (r *fakeRuntime) Events() <-chan domain.Event { return r.events }
func (r *fakeRuntime) Send(_ context.Context, turn domain.TurnID, text string) error {
	r.mu.Lock()
	r.sent = append(r.sent, sentMsg{turn: turn, text: text})
	r.mu.Unlock()
	return nil
}
func (r *fakeRuntime) Steer(_ context.Context, _ string) error    { return nil }
func (r *fakeRuntime) Interrupt(_ context.Context) error          { return nil }
func (r *fakeRuntime) StopTask(_ context.Context, _ string) error { return nil }
func (r *fakeRuntime) Respond(_ context.Context, _ domain.RequestID, _ app.RequestAnswer) error {
	return nil
}
func (r *fakeRuntime) Close() error {
	r.once.Do(func() { close(r.events) })
	return nil
}

type fakeFactory struct {
	mu       sync.Mutex
	reqs     []app.StartRequest
	runtimes []*fakeRuntime
	err      error
}

func (f *fakeFactory) Start(_ context.Context, req app.StartRequest) (app.AgentRuntime, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if f.err != nil {
		return nil, f.err
	}
	if len(f.runtimes) > 0 {
		rt := f.runtimes[0]
		f.runtimes = f.runtimes[1:]
		return rt, nil
	}
	return newFakeRuntime("rt"), nil
}

func (f *fakeFactory) requests() []app.StartRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]app.StartRequest(nil), f.reqs...)
}

func newArchiveManager(t *testing.T) (*app.Manager, *memSessionRepo, *fakeBus, *fakeFactory) {
	t.Helper()
	repo := newMemSessionRepo()
	bus := newFakeBus()
	factory := &fakeFactory{}
	m := app.NewManager(app.ManagerConfig{Repo: repo, Eraser: repo, Bus: bus, Runtimes: factory})
	t.Cleanup(m.Close)
	return m, repo, bus, factory
}

type fakeGit struct {
	top       string
	changes   []app.FileChange
	commits   int
	removed   []domain.Worktree
	removeErr error
	removeEr  error
	deleted   []string
	chErr     error
	diffErr   error
}

func (g *fakeGit) Toplevel(_ context.Context, dir string) (string, error) {
	if g.top != "" {
		return g.top, nil
	}
	return dir, nil
}
func (g *fakeGit) AddWorktree(_ context.Context, repo, path, branch string) (domain.Worktree, error) {
	return domain.Worktree{Repo: repo, Path: path, Branch: branch}, nil
}
func (g *fakeGit) ContinueWorktree(_ context.Context, repo, path, branch string) (domain.Worktree, error) {
	return domain.Worktree{Repo: repo, Path: path, Branch: branch}, nil
}
func (g *fakeGit) RemoveWorktree(_ context.Context, wt domain.Worktree, _ bool) error {
	if g.removeErr != nil {
		return g.removeErr
	}
	if g.removeEr != nil {
		return g.removeEr
	}
	g.removed = append(g.removed, wt)
	return nil
}
func (g *fakeGit) DeleteBranch(_ context.Context, _, branch string) error {
	g.deleted = append(g.deleted, branch)
	return nil
}
func (g *fakeGit) ChangesInScope(_ context.Context, _, _ string, _ app.ChangeScope) ([]app.FileChange, error) {
	if g.chErr != nil {
		return nil, g.chErr
	}
	return append([]app.FileChange(nil), g.changes...), nil
}
func (g *fakeGit) FileDiffInScope(_ context.Context, _, _, path string, _ app.ChangeScope) (string, error) {
	if g.diffErr != nil {
		return "", g.diffErr
	}
	return "diff " + path, nil
}
func (g *fakeGit) ChangeLocation(_ context.Context, _ string) app.ChangeLocation {
	return app.ChangeLocation{}
}
func (g *fakeGit) Commits(_ context.Context, _, _ string) (int, error) { return g.commits, nil }
func (g *fakeGit) Ahead(_ context.Context, _, _ string) (int, string, error) {
	return 0, "", nil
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

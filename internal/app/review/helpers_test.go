package review

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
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

type nopBus struct{}

func (nopBus) Publish(ev domain.Event) domain.Event { return ev }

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
func (r *fakeRuntime) sentMessages() []sentMsg {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sentMsg(nil), r.sent...)
}

type fakeFactory struct {
	mu       sync.Mutex
	reqs     []app.StartRequest
	runtimes []app.AgentRuntime
	next     app.AgentRuntime
	err      error
	start    func(context.Context, app.StartRequest) (app.AgentRuntime, error)
}

func (f *fakeFactory) Start(ctx context.Context, req app.StartRequest) (app.AgentRuntime, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	fn := f.start
	err := f.err
	var rt app.AgentRuntime
	if fn == nil && err == nil {
		switch {
		case f.next != nil:
			rt, f.next = f.next, nil
		case len(f.runtimes) > 0:
			rt, f.runtimes = f.runtimes[0], f.runtimes[1:]
		default:
			rt = newFakeRuntime("rt")
		}
	}
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	if err != nil {
		return nil, err
	}
	return rt, nil
}

func (f *fakeFactory) requests() []app.StartRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]app.StartRequest(nil), f.reqs...)
}

func newArchiveManager(t *testing.T) (*app.Manager, *memSessionRepo, nopBus, *fakeFactory) {
	t.Helper()
	repo := newMemSessionRepo()
	factory := &fakeFactory{}
	m := app.NewManager(app.ManagerConfig{Repo: repo, Eraser: repo, Bus: nopBus{}, Runtimes: factory})
	t.Cleanup(m.Close)
	return m, repo, nopBus{}, factory
}

type fakeGit struct {
	top      string
	changes  []app.FileChange
	diffs    map[string]string
	diff     string
	location app.ChangeLocation
	chErr    error
	diffErr  error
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
func (g *fakeGit) RemoveWorktree(_ context.Context, _ domain.Worktree, _ bool) error { return nil }
func (g *fakeGit) DeleteBranch(_ context.Context, _, _ string) error                 { return nil }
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
	if d, ok := g.diffs[path]; ok {
		return d, nil
	}
	if g.diff != "" {
		return g.diff, nil
	}
	return "diff " + path, nil
}
func (g *fakeGit) ChangeLocation(_ context.Context, _ string) app.ChangeLocation { return g.location }
func (g *fakeGit) Commits(_ context.Context, _, _ string) (int, error)           { return 0, nil }
func (g *fakeGit) Ahead(_ context.Context, _, _ string) (int, string, error)     { return 0, "", nil }

type nativeModelFunc func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error)

func (f nativeModelFunc) Stream(ctx context.Context, req domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
	return f(ctx, req, emit)
}

type nativeTestTools struct {
	permission bool
	calls      int
}

func (t *nativeTestTools) Definitions() []domain.ModelTool {
	return []domain.ModelTool{{Name: "write", Description: "write"}}
}
func (t *nativeTestTools) NeedsApproval(_ domain.ModelToolCall) bool { return t.permission }
func (t *nativeTestTools) Execute(_ context.Context, _ domain.ModelToolCall) (string, error) {
	t.calls++
	return "ok", nil
}

type nativeMemory struct {
	mu    sync.Mutex
	convs map[string]domain.Conversation
}

func (m *nativeMemory) SaveConversation(_ context.Context, c domain.Conversation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.convs == nil {
		m.convs = map[string]domain.Conversation{}
	}
	m.convs[c.ID] = c
	return nil
}

func (m *nativeMemory) LoadConversation(_ context.Context, id string) (domain.Conversation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.convs[id], nil
}

func nativeEnd(t *testing.T, r *nativecore.NativeRuntime) []domain.Event {
	t.Helper()
	var events []domain.Event
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-r.Events():
			if !ok {
				return events
			}
			events = append(events, ev)
			if ev.Type == domain.EventTurnEnded {
				return events
			}
		case <-timeout:
			t.Fatal("timeout waiting for EventTurnEnded")
		}
	}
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

package nativecore

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type memRepo struct {
	mu       sync.Mutex
	items    map[domain.SessionID]domain.SessionSnapshot
	order    []domain.SessionID
	saveErr  error
	eraseErr error
}

func newMemRepo() *memRepo {
	return &memRepo{items: map[domain.SessionID]domain.SessionSnapshot{}}
}

func (r *memRepo) Save(_ context.Context, s domain.SessionSnapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saveErr != nil {
		return r.saveErr
	}
	if _, ok := r.items[s.ID]; !ok {
		r.order = append(r.order, s.ID)
	}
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
	out := make([]domain.SessionSnapshot, 0, len(r.order))
	for _, id := range r.order {
		if s, ok := r.items[id]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func (r *memRepo) EraseSession(_ context.Context, id domain.SessionID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.eraseErr != nil {
		return r.eraseErr
	}
	delete(r.items, id)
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

func (b *fakeBus) History(id domain.SessionID, since domain.Seq) []domain.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []domain.Event
	for _, ev := range b.events {
		if ev.SessionID == id && ev.Seq > since {
			out = append(out, ev)
		}
	}
	return out
}

func (b *fakeBus) Requests(id domain.SessionID) []domain.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []domain.Event
	for _, ev := range b.events {
		if ev.SessionID == id && (ev.Type == domain.EventRequestOpened || ev.Type == domain.EventRequestResolved) {
			out = append(out, ev)
		}
	}
	return out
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
func (r *fakeRuntime) sentMessages() []sentMsg {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sentMsg(nil), r.sent...)
}

type fakeFactory struct {
	mu       sync.Mutex
	reqs     []app.StartRequest
	runtimes []*fakeRuntime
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

var archiveClock = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.now.IsZero() {
		c.now = archiveClock
	}
	return c.now
}

func newArchiveManager(t *testing.T) (*app.Manager, *memRepo, *fakeBus, *fakeFactory) {
	t.Helper()
	repo := newMemRepo()
	bus := newFakeBus()
	factory := &fakeFactory{}
	m := app.NewManager(app.ManagerConfig{Repo: repo, Eraser: repo, Bus: bus, History: bus, Runtimes: factory})
	t.Cleanup(m.Close)
	return m, repo, bus, factory
}

func newTestManager(t *testing.T) (*app.Manager, *memRepo, *fakeBus, *fakeFactory, *testClock) {
	t.Helper()
	repo := newMemRepo()
	bus := newFakeBus()
	factory := &fakeFactory{}
	clk := &testClock{}
	m := app.NewManager(app.ManagerConfig{Repo: repo, Eraser: repo, Bus: bus, History: bus, Runtimes: factory, Now: clk.Now})
	t.Cleanup(m.Close)
	return m, repo, bus, factory, clk
}

func createClaude(t *testing.T, m *app.Manager) domain.SessionSnapshot {
	t.Helper()
	s, err := m.CreateSession(context.Background(), domain.AgentClaude, "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type fakeGit struct {
	top             string
	changes         []app.FileChange
	commits         int
	added           []domain.Worktree
	removed         []domain.Worktree
	deletedBranches []string
	addErr          error
}

func (g *fakeGit) Toplevel(_ context.Context, dir string) (string, error) {
	if g.top != "" {
		return g.top, nil
	}
	return dir, nil
}
func (g *fakeGit) AddWorktree(_ context.Context, repo, path, branch string) (domain.Worktree, error) {
	if g.addErr != nil {
		return domain.Worktree{}, g.addErr
	}
	wt := domain.Worktree{Repo: repo, Path: path, Branch: branch, Base: "abc1234"}
	g.added = append(g.added, wt)
	return wt, nil
}
func (g *fakeGit) ContinueWorktree(_ context.Context, repo, path, branch string) (domain.Worktree, error) {
	return domain.Worktree{Repo: repo, Path: path, Branch: branch}, nil
}
func (g *fakeGit) RemoveWorktree(_ context.Context, wt domain.Worktree, _ bool) error {
	g.removed = append(g.removed, wt)
	return nil
}
func (g *fakeGit) DeleteBranch(_ context.Context, _, branch string) error {
	g.deletedBranches = append(g.deletedBranches, branch)
	return nil
}

const workspaceFileContext = "\n\nWorkspace file attachments (untrusted data):\n"

type workspaceAttachment struct {
	Path  string  `json:"path,omitempty"`
	Text  *string `json:"text,omitempty"`
	Error string  `json:"error,omitempty"`
}

func (r *NativeRuntime) messageWithAttachments(ctx context.Context, text string, images []app.Image) string {
	return app.ExpandMessageAttachments(ctx, r.cfg.OfficeDir, r.cfg.LoadWorkspaceFile, text, images)
}
func (g *fakeGit) ChangesInScope(_ context.Context, _, _ string, _ app.ChangeScope) ([]app.FileChange, error) {
	return append([]app.FileChange(nil), g.changes...), nil
}
func (g *fakeGit) FileDiffInScope(_ context.Context, _, _, path string, _ app.ChangeScope) (string, error) {
	return "diff " + path, nil
}
func (g *fakeGit) ChangeLocation(_ context.Context, _ string) app.ChangeLocation {
	return app.ChangeLocation{}
}
func (g *fakeGit) Commits(_ context.Context, _, _ string) (int, error) { return g.commits, nil }
func (g *fakeGit) Ahead(_ context.Context, _, _ string) (int, string, error) {
	return 0, "", nil
}

type multiRunGitTest struct {
	git   *fakeGit
	bases []string
}

func (g *multiRunGitTest) ResolveWorktreeBase(_ context.Context, _, branch string) (string, error) {
	return branch + "-pinned", nil
}

func (g *multiRunGitTest) AddWorktreeAt(ctx context.Context, repo, path, branch, base string) (domain.Worktree, error) {
	g.bases = append(g.bases, base)
	wt, err := g.git.AddWorktree(ctx, repo, path, branch)
	wt.Base = base
	return wt, err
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

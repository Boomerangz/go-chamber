package knowledge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakePKRepo struct {
	entries map[string]domain.ProjectEntry
	pins    map[domain.SessionID][]domain.ProjectEntry
	err     error
}

func newFakePKRepo() *fakePKRepo {
	return &fakePKRepo{
		entries: map[string]domain.ProjectEntry{},
		pins:    map[domain.SessionID][]domain.ProjectEntry{},
	}
}

func (r *fakePKRepo) ListProjectEntries(_ context.Context, _ string) ([]domain.ProjectEntry, error) {
	if r.err != nil {
		return nil, r.err
	}
	var out []domain.ProjectEntry
	for _, e := range r.entries {
		out = append(out, e)
	}
	return out, nil
}

func (r *fakePKRepo) GetProjectEntry(_ context.Context, _ string, id string) (domain.ProjectEntry, error) {
	if r.err != nil {
		return domain.ProjectEntry{}, r.err
	}
	e, ok := r.entries[id]
	if !ok {
		return domain.ProjectEntry{}, ErrProjectEntryMissing
	}
	return e, nil
}

func (r *fakePKRepo) SaveProjectEntry(_ context.Context, _ string, e domain.ProjectEntry) (domain.ProjectEntry, error) {
	if r.err != nil {
		return domain.ProjectEntry{}, r.err
	}
	e.Revision++
	r.entries[e.ID] = e
	return e, nil
}

func (r *fakePKRepo) DeleteProjectEntry(_ context.Context, _ string, id string, rev int64, _ time.Time) error {
	if r.err != nil {
		return r.err
	}
	e, ok := r.entries[id]
	if !ok {
		return ErrProjectEntryMissing
	}
	if e.Revision != rev {
		return ErrProjectEntryChanged
	}
	delete(r.entries, id)
	return nil
}

func (r *fakePKRepo) ListProjectPins(_ context.Context, _ string, sid domain.SessionID) ([]domain.ProjectEntry, error) {
	return r.pins[sid], r.err
}

func (r *fakePKRepo) SetProjectPin(_ context.Context, _ string, sid domain.SessionID, id string, pinned bool) error {
	if r.err != nil {
		return r.err
	}
	if pinned {
		r.pins[sid] = append(r.pins[sid], r.entries[id])
	} else {
		r.pins[sid] = nil
	}
	return nil
}

func (r *fakePKRepo) LinkProjectPlanSession(_ context.Context, _ string, id string, rev int64, sid domain.SessionID, _ time.Time) (domain.ProjectEntry, error) {
	if r.err != nil {
		return domain.ProjectEntry{}, r.err
	}
	e, ok := r.entries[id]
	if !ok {
		return domain.ProjectEntry{}, ErrProjectEntryMissing
	}
	if e.Revision != rev {
		return domain.ProjectEntry{}, ErrProjectEntryChanged
	}
	e.SessionID = sid
	e.Revision++
	r.entries[id] = e
	return e, nil
}

type fakeFolderProbe struct {
	existing map[string]bool
	err      error
}

func (p fakeFolderProbe) FolderExists(path string) (bool, error) {
	if p.err != nil {
		return false, p.err
	}
	return p.existing[path], nil
}

type fakeSessionRepo struct {
	sessions map[domain.SessionID]domain.SessionSnapshot
	err      error
}

func (r *fakeSessionRepo) Save(_ context.Context, s domain.SessionSnapshot) error {
	r.sessions[s.ID] = s
	return r.err
}

func (r *fakeSessionRepo) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	if r.err != nil {
		return domain.SessionSnapshot{}, r.err
	}
	s, ok := r.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}

func (r *fakeSessionRepo) List(_ context.Context) ([]domain.SessionSnapshot, error) {
	if r.err != nil {
		return nil, r.err
	}
	var out []domain.SessionSnapshot
	for _, s := range r.sessions {
		out = append(out, s)
	}
	return out, nil
}

type fakeHandoffSource struct {
	items map[domain.ItemID]*domain.Item
	err   error
}

func (f fakeHandoffSource) HandoffItem(_ context.Context, _ domain.SessionID, id domain.ItemID) (*domain.Item, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.items[id], nil
}

type nopBus struct{}

func (nopBus) Publish(ev domain.Event) domain.Event { return ev }

type errRuntimeFactory struct{}

func (errRuntimeFactory) Start(_ context.Context, _ app.StartRequest) (app.AgentRuntime, error) {
	return nil, errors.New("runtime unavailable")
}

type fakeQueueRepo struct {
	items []app.QueuedMessage
}

func (r *fakeQueueRepo) AddQueuedMessage(_ context.Context, _ domain.SessionID, item app.QueuedMessage) error {
	r.items = append(r.items, item)
	return nil
}
func (r *fakeQueueRepo) ListQueuedMessages(_ context.Context, _ domain.SessionID) ([]app.QueuedMessage, error) {
	return append([]app.QueuedMessage(nil), r.items...), nil
}
func (r *fakeQueueRepo) TakeQueuedMessage(_ context.Context, _ domain.SessionID, _ string) (*app.QueuedMessage, error) {
	return nil, nil
}
func (r *fakeQueueRepo) ClaimQueuedMessage(_ context.Context, _ domain.SessionID) (*app.QueuedMessage, error) {
	return nil, nil
}
func (r *fakeQueueRepo) FinishQueuedMessage(_ context.Context, _ domain.SessionID, _ string, _ app.QueueState, _ string) error {
	return nil
}
func (r *fakeQueueRepo) RecoverQueuedMessages(_ context.Context) error { return nil }
func (r *fakeQueueRepo) QueuedSessionIDs(_ context.Context) ([]domain.SessionID, error) {
	return nil, nil
}
func (r *fakeQueueRepo) ScheduledMessageCurrent(_ context.Context, _ domain.SessionID, _, _ string) (bool, error) {
	return true, nil
}
func (r *fakeQueueRepo) CancelScheduledMessages(_ context.Context, _ domain.SessionID, _ string) (bool, error) {
	return false, nil
}

func TestProjectKnowledgeCRUDAndResolve(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := newFakePKRepo()
	proj := t.TempDir()
	other := t.TempDir()

	rootErr := errors.New("git boom")
	probeErr := errors.New("stat boom")
	pk := NewProjectKnowledge(repo, func(_ context.Context, dir string) (string, error) {
		if dir == other {
			return "", app.ErrNotRepository
		}
		return dir, nil
	}, fakeFolderProbe{existing: map[string]bool{proj: true, other: true}}, func() time.Time { return now })

	if _, err := pk.Resolve(ctx, "relative/path"); !errors.Is(err, ErrProjectKnowledgeFolder) {
		t.Fatalf("relative err = %v", err)
	}
	if _, err := pk.Resolve(ctx, "/does/not/exist"); !errors.Is(err, ErrProjectKnowledgeFolder) {
		t.Fatalf("missing err = %v", err)
	}
	scope, err := pk.Resolve(ctx, proj)
	if err != nil || !scope.Git {
		t.Fatalf("git resolve = %+v, %v", scope, err)
	}
	scopeNoGit, err := pk.Resolve(ctx, other)
	if err != nil || scopeNoGit.Git {
		t.Fatalf("non-git resolve = %+v, %v", scopeNoGit, err)
	}

	pkProbeErr := NewProjectKnowledge(repo, func(_ context.Context, dir string) (string, error) { return dir, nil }, fakeFolderProbe{err: probeErr}, func() time.Time { return now })
	if _, err := pkProbeErr.Resolve(ctx, proj); !errors.Is(err, probeErr) {
		t.Fatalf("probe err = %v", err)
	}
	pkRootErr := NewProjectKnowledge(repo, func(_ context.Context, _ string) (string, error) { return "", rootErr }, fakeFolderProbe{existing: map[string]bool{proj: true}}, func() time.Time { return now })
	if _, err := pkRootErr.Resolve(ctx, proj); !errors.Is(err, rootErr) {
		t.Fatalf("root err = %v", err)
	}

	if _, err := pk.Save(ctx, scope, domain.ProjectEntry{Kind: domain.ProjectNote, Title: ""}, true); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("empty title err = %v", err)
	}
	saved, err := pk.Save(ctx, scope, domain.ProjectEntry{Kind: domain.ProjectPlan, Title: "  Plan A ", Body: "Do it"}, true)
	if err != nil || saved.ID == "" || !saved.FromAgent {
		t.Fatalf("save = %+v, %v", saved, err)
	}
	if list, err := pk.List(ctx, scope); err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := pk.Delete(ctx, scope, "", 1); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("delete empty id err = %v", err)
	}
	if err := pk.Delete(ctx, scope, saved.ID, saved.Revision); err != nil {
		t.Fatalf("delete err = %v", err)
	}
}

func TestProjectKnowledgePinsLinksAndNotes(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := newFakePKRepo()
	proj := t.TempDir()
	other := t.TempDir()

	sessions := &fakeSessionRepo{sessions: map[domain.SessionID]domain.SessionSnapshot{
		"s-native":   {ID: "s-native", Agent: domain.AgentNative, Cwd: proj},
		"s-wt":       {ID: "s-wt", Agent: domain.AgentNative, Cwd: proj + "/wt", Worktree: &domain.Worktree{Repo: proj, Path: proj + "/wt"}},
		"s-claude":   {ID: "s-claude", Agent: domain.AgentClaude, Cwd: proj},
		"s-other":    {ID: "s-other", Agent: domain.AgentNative, Cwd: other},
		"s-gone":     {ID: "s-gone", Agent: domain.AgentNative, Cwd: "/nonexistent/folder"},
		"s-archived": {ID: "s-archived", Agent: domain.AgentNative, Cwd: proj, ArchivedAt: now},
	}}
	handoff := fakeHandoffSource{items: map[domain.ItemID]*domain.Item{
		"m-user":  {ID: "m-user", Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: "## Important note\nBody"},
		"m-empty": {ID: "m-empty", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "   "},
	}}
	pk := NewProjectKnowledge(repo, func(_ context.Context, dir string) (string, error) { return dir, nil },
		fakeFolderProbe{existing: map[string]bool{proj: true, other: true}}, func() time.Time { return now })
	scope, _ := pk.Resolve(ctx, proj)

	// Without sessions/messages wired.
	if ok, err := pk.CanPin(ctx, scope, "s-native"); err != nil || ok {
		t.Fatalf("nil sessions CanPin = %v, %v", ok, err)
	}
	if _, _, err := pk.SaveMessageNote(ctx, "s-native", "m-user"); !errors.Is(err, ErrProjectNoteMessage) {
		t.Fatalf("nil deps SaveMessageNote = %v", err)
	}

	pk.WithSessions(sessions).WithMessageSources(handoff)
	for _, tc := range []struct {
		id   domain.SessionID
		want bool
	}{
		{"", false},
		{"missing", false},
		{"s-claude", false},
		{"s-archived", false},
		{"s-gone", false},
		{"s-other", false},
		{"s-native", true},
		{"s-wt", true},
	} {
		got, err := pk.CanPin(ctx, scope, tc.id)
		if err != nil || got != tc.want {
			t.Fatalf("CanPin(%q) = %v, %v; want %v", tc.id, got, err, tc.want)
		}
	}

	todo, _ := pk.Save(ctx, scope, domain.ProjectEntry{Kind: domain.ProjectTodo, Title: "Todo 1"}, false)
	plan, _ := pk.Save(ctx, scope, domain.ProjectEntry{Kind: domain.ProjectPlan, Title: "Plan 1"}, false)
	if err := pk.SetPin(ctx, scope, "s-claude", plan.ID, true); !errors.Is(err, ErrProjectPinSession) {
		t.Fatalf("SetPin wrong session = %v", err)
	}
	if err := pk.SetPin(ctx, scope, "s-native", "missing", true); !errors.Is(err, ErrProjectEntryMissing) {
		t.Fatalf("SetPin missing entry = %v", err)
	}
	if err := pk.SetPin(ctx, scope, "s-native", todo.ID, true); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("SetPin todo = %v", err)
	}
	if err := pk.SetPin(ctx, scope, "s-native", plan.ID, true); err != nil {
		t.Fatalf("SetPin plan = %v", err)
	}
	if pins, err := pk.Pins(ctx, scope, "s-native"); err != nil || len(pins) != 1 {
		t.Fatalf("Pins = %+v, %v", pins, err)
	}

	// LinkPlanSession checks.
	if _, err := pk.LinkPlanSession(ctx, scope, plan.ID, 0, "s-native"); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("LinkPlanSession bad rev = %v", err)
	}
	if _, err := pk.LinkPlanSession(ctx, scope, plan.ID, plan.Revision, "s-claude"); !errors.Is(err, ErrProjectPlanSession) {
		t.Fatalf("LinkPlanSession bad session = %v", err)
	}
	if linked, err := pk.LinkPlanSession(ctx, scope, plan.ID, plan.Revision, "s-native"); err != nil || linked.SessionID != "s-native" {
		t.Fatalf("LinkPlanSession ok = %+v, %v", linked, err)
	}

	// SaveMessageNote checks.
	if _, _, err := pk.SaveMessageNote(ctx, "missing", "m-user"); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("missing session note = %v", err)
	}
	if _, _, err := pk.SaveMessageNote(ctx, "s-claude", "m-user"); !errors.Is(err, ErrProjectNoteMessage) {
		t.Fatalf("claude note = %v", err)
	}
	if _, _, err := pk.SaveMessageNote(ctx, "s-native", "m-empty"); !errors.Is(err, ErrProjectNoteMessage) {
		t.Fatalf("empty note = %v", err)
	}
	note, noteScope, err := pk.SaveMessageNote(ctx, "s-wt", "m-user")
	if err != nil || note.Title != "Important note" || noteScope.Folder != scope.Folder {
		t.Fatalf("SaveMessageNote = %+v %+v %v", note, noteScope, err)
	}

	// Session repo error branch.
	sessions.err = errors.New("db down")
	if _, err := pk.CanPin(ctx, scope, "s-native"); err == nil {
		t.Fatal("expected db error from CanPin")
	}
	if err := pk.SetPin(ctx, scope, "s-native", plan.ID, true); err == nil {
		t.Fatal("expected db error from SetPin")
	}
	sessions.err = nil
}

func TestProjectKnowledgeRunsQueueAndErrors(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := newFakePKRepo()
	proj := t.TempDir()
	other := t.TempDir()

	sRepo := &fakeSessionRepo{sessions: map[domain.SessionID]domain.SessionSnapshot{
		"s1":      {ID: "s1", Agent: domain.AgentNative, Cwd: proj},
		"s-other": {ID: "s-other", Agent: domain.AgentNative, Cwd: other},
	}}
	mgr := app.NewManager(app.ManagerConfig{Repo: sRepo, Bus: nopBus{}, Runtimes: errRuntimeFactory{}})
	t.Cleanup(mgr.Close)
	q := app.NewMessageQueue(ctx, mgr, &fakeQueueRepo{})

	pk := NewProjectKnowledge(repo, func(_ context.Context, dir string) (string, error) { return dir, nil },
		fakeFolderProbe{existing: map[string]bool{proj: true, other: true}}, func() time.Time { return now }).
		WithSessions(sRepo)
	scope, _ := pk.Resolve(ctx, proj)
	plan, _ := pk.Save(ctx, scope, domain.ProjectEntry{Kind: domain.ProjectPlan, Title: "Ship it", Body: "details"}, false)
	note, _ := pk.Save(ctx, scope, domain.ProjectEntry{Kind: domain.ProjectNote, Title: "Just a note"}, false)
	todo, _ := pk.Save(ctx, scope, domain.ProjectEntry{Kind: domain.ProjectTodo, Title: "Do a thing"}, false)

	runs := NewProjectKnowledgeRuns(pk, mgr, nil, q)

	if _, err := runs.Run(ctx, scope, "missing", ProjectEntryRun{Revision: 1, Target: "new"}); !errors.Is(err, ErrProjectEntryMissing) {
		t.Fatalf("missing = %v", err)
	}
	if _, err := runs.Run(ctx, scope, plan.ID, ProjectEntryRun{Revision: 99, Target: "new"}); !errors.Is(err, ErrProjectEntryChanged) {
		t.Fatalf("changed = %v", err)
	}
	if _, err := runs.Run(ctx, scope, todo.ID, ProjectEntryRun{Revision: todo.Revision, Target: "new", Intent: "improve"}); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("improve todo = %v", err)
	}
	neg := int64(-1)
	if _, err := runs.Run(ctx, scope, plan.ID, ProjectEntryRun{Revision: plan.Revision, Target: "new", TokenBudget: &neg}); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("neg budget = %v", err)
	}
	if _, err := runs.Run(ctx, scope, note.ID, ProjectEntryRun{Revision: note.Revision, Target: "new"}); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("run note = %v", err)
	}
	if _, err := runs.Run(ctx, scope, plan.ID, ProjectEntryRun{Revision: plan.Revision, Target: "linked"}); !errors.Is(err, ErrProjectPlanSession) {
		t.Fatalf("unlinked = %v", err)
	}
	if _, err := runs.Run(ctx, scope, plan.ID, ProjectEntryRun{Revision: plan.Revision, Target: "worktree"}); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("nil worktrees = %v", err)
	}
	if _, err := runs.Run(ctx, scope, plan.ID, ProjectEntryRun{Revision: plan.Revision, Target: "bogus"}); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("bogus target = %v", err)
	}
	if _, err := runs.Run(ctx, scope, plan.ID, ProjectEntryRun{Revision: plan.Revision, Target: "current", Session: "missing"}); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("missing current session = %v", err)
	}
	if _, err := runs.Run(ctx, scope, plan.ID, ProjectEntryRun{Revision: plan.Revision, Target: "current", Session: "s-other"}); !errors.Is(err, domain.ErrInvalidProjectEntry) {
		t.Fatalf("wrong project session = %v", err)
	}
	res, err := runs.Run(ctx, scope, plan.ID, ProjectEntryRun{Revision: plan.Revision, Target: "current", Session: "s1", Intent: "improve"})
	if err != nil || !res.Queued || res.Session != "s1" {
		t.Fatalf("queue current = %+v, %v", res, err)
	}
	// Now plan is linked to s1 (revision incremented); test linked target too.
	plan, _ = pk.Get(ctx, scope, plan.ID)
	res, err = runs.Run(ctx, scope, plan.ID, ProjectEntryRun{Revision: plan.Revision, Target: "linked"})
	if err != nil || !res.Queued || res.Session != "s1" {
		t.Fatalf("queue linked = %+v, %v", res, err)
	}
	// New session target (SendMessage fails since no runtime configured, which exercises result.Error path cleanly).
	res, err = runs.Run(ctx, scope, todo.ID, ProjectEntryRun{Revision: todo.Revision, Target: "new"})
	if err != nil || res.Session == "" || res.Error == "" {
		t.Fatalf("new session = %+v, %v", res, err)
	}
}

func TestFeedbackErrorBranches(t *testing.T) {
	ctx := context.Background()
	st := &fakeFeedbackStore{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: "/tmp"},
		},
		items: map[domain.ItemID]*domain.Item{},
	}
	fb := NewFeedback(st, st, st, nil)
	if _, err := fb.List(ctx, "missing"); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("list missing = %v", err)
	}
	if _, err := fb.PutMessage(ctx, "missing", "a1", domain.RatingUp, ""); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("put missing session = %v", err)
	}
	if _, err := fb.PutMessage(ctx, "s1", "", domain.RatingUp, ""); !errors.Is(err, ErrFeedbackNotFound) {
		t.Fatalf("put empty item = %v", err)
	}
	if _, err := fb.PutMessage(ctx, "s1", "a1", domain.FeedbackRating("bad"), ""); !errors.Is(err, ErrFeedbackInvalid) {
		t.Fatalf("put bad rating = %v", err)
	}
	if _, err := fb.PutMessage(ctx, "s1", "a1", domain.RatingNone, ""); !errors.Is(err, ErrFeedbackInvalid) {
		t.Fatalf("put empty payload = %v", err)
	}
	if _, err := fb.PutMessage(ctx, "s1", "missing-item", domain.RatingUp, ""); !errors.Is(err, ErrFeedbackNotFound) {
		t.Fatalf("put missing item = %v", err)
	}
	if err := fb.DeleteMessage(ctx, "missing", "a1"); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("del msg missing session = %v", err)
	}
	if err := fb.DeleteSession(ctx, "missing"); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("del sess missing session = %v", err)
	}
	if _, err := fb.PutSession(ctx, "missing", domain.RatingUp, ""); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("put sess missing = %v", err)
	}
	if _, err := fb.PutSession(ctx, "s1", domain.FeedbackRating("bad"), ""); !errors.Is(err, ErrFeedbackInvalid) {
		t.Fatalf("put sess bad rating = %v", err)
	}
	if _, err := fb.PutSession(ctx, "s1", domain.RatingUp, "\xff"); !errors.Is(err, ErrFeedbackInvalid) {
		t.Fatalf("put sess invalid utf8 = %v", err)
	}
}

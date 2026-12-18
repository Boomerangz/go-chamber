package scheduler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type memSchedRepo struct {
	mu       sync.Mutex
	tasks    map[string]app.ScheduledTask
	runs     map[string][]app.ScheduledRun
	cleanups []app.ScheduledWorktreeCleanup
}

func newMemSchedRepo() *memSchedRepo {
	return &memSchedRepo{
		tasks: map[string]app.ScheduledTask{},
		runs:  map[string][]app.ScheduledRun{},
	}
}

func (r *memSchedRepo) ListScheduledTasks(context.Context) ([]app.ScheduledTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]app.ScheduledTask, 0, len(r.tasks))
	for _, t := range r.tasks {
		out = append(out, t)
	}
	return out, nil
}
func (r *memSchedRepo) GetScheduledTask(_ context.Context, id string) (app.ScheduledTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tasks[id]
	if !ok {
		return app.ScheduledTask{}, app.ErrScheduledTaskMissing
	}
	return t, nil
}
func (r *memSchedRepo) SaveScheduledTask(_ context.Context, t app.ScheduledTask) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t.Revision++
	r.tasks[t.ID] = t
	return nil
}
func (r *memSchedRepo) DeleteScheduledTask(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.tasks[id]; !ok {
		return app.ErrScheduledTaskMissing
	}
	delete(r.tasks, id)
	return nil
}
func (r *memSchedRepo) ApplyLoopChanges(_ context.Context, saves, removals []app.ScheduledTask) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range saves {
		s.Revision++
		r.tasks[s.ID] = s
	}
	for _, rm := range removals {
		delete(r.tasks, rm.ID)
	}
	return nil
}
func (r *memSchedRepo) ClaimScheduledRun(_ context.Context, task app.ScheduledTask, run *app.ScheduledRun, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tasks[task.ID] = task
	r.runs[task.ID] = append(r.runs[task.ID], *run)
	return true, nil
}
func (r *memSchedRepo) SaveScheduledRunResult(_ context.Context, run app.ScheduledRun) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs[run.TaskID] = append(r.runs[run.TaskID], run)
	return nil
}
func (r *memSchedRepo) ListScheduledRuns(_ context.Context, id string) ([]app.ScheduledRun, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]app.ScheduledRun(nil), r.runs[id]...), nil
}
func (r *memSchedRepo) InterruptScheduledDispatches(context.Context) error { return nil }
func (r *memSchedRepo) SaveScheduledWorktreeCleanup(_ context.Context, job app.ScheduledWorktreeCleanup) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cleanups = append(r.cleanups, job)
	return nil
}
func (r *memSchedRepo) PendingScheduledWorktreeCleanups(context.Context) ([]app.ScheduledWorktreeCleanup, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]app.ScheduledWorktreeCleanup(nil), r.cleanups...), nil
}

type fakeSessionStore struct {
	mu       sync.Mutex
	sessions map[domain.SessionID]domain.SessionSnapshot
}

func (s *fakeSessionStore) Save(_ context.Context, snap domain.SessionSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[snap.ID] = snap
	return nil
}
func (s *fakeSessionStore) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return snap, nil
}
func (s *fakeSessionStore) List(context.Context) ([]domain.SessionSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.SessionSnapshot, 0, len(s.sessions))
	for _, snap := range s.sessions {
		out = append(out, snap)
	}
	return out, nil
}

type nopBus struct{}

func (nopBus) Publish(ev domain.Event) domain.Event { return ev }

type stubRuntime struct {
	id     domain.SessionID
	events chan domain.Event
	once   sync.Once
}

func (r *stubRuntime) NativeID() string            { return "n1" }
func (r *stubRuntime) Events() <-chan domain.Event { return r.events }
func (r *stubRuntime) Send(_ context.Context, _ domain.TurnID, _ string) error {
	r.events <- domain.Event{SessionID: r.id, Type: domain.EventTurnStarted}
	r.events <- domain.Event{SessionID: r.id, Type: domain.EventTurnEnded}
	return nil
}
func (r *stubRuntime) Steer(_ context.Context, _ string) error    { return nil }
func (r *stubRuntime) Interrupt(_ context.Context) error          { return nil }
func (r *stubRuntime) StopTask(_ context.Context, _ string) error { return nil }
func (r *stubRuntime) Respond(_ context.Context, _ domain.RequestID, _ app.RequestAnswer) error {
	return nil
}
func (r *stubRuntime) Close() error {
	r.once.Do(func() { close(r.events) })
	return nil
}

type stubRuntimeFactory struct{}

func (stubRuntimeFactory) Start(_ context.Context, req app.StartRequest) (app.AgentRuntime, error) {
	return &stubRuntime{id: req.SessionID, events: make(chan domain.Event, 8)}, nil
}

type fakeChatDefaults struct{ d app.ChatDefaults }

func (f fakeChatDefaults) LoadChatDefaults(context.Context) (app.ChatDefaults, error) {
	return f.d, nil
}
func (f fakeChatDefaults) SaveChatDefaults(context.Context, app.ChatDefaults) error { return nil }

type fakeLoopFiles struct {
	files map[string]LoopFile
	defs  map[string]LoopDefinition
}

func (f *fakeLoopFiles) Scan(_ context.Context, cwd string) (string, []LoopFile, error) {
	var out []LoopFile
	for _, lf := range f.files {
		out = append(out, lf)
	}
	return cwd, out, nil
}
func (f *fakeLoopFiles) Read(path string) (LoopDocument, error) {
	lf, ok := f.files[path]
	if !ok {
		return LoopDocument{}, app.ErrScheduledTaskMissing
	}
	return lf.LoopDocument, nil
}
func (f *fakeLoopFiles) Parse(md string) (LoopDefinition, error) {
	if def, ok := f.defs[md]; ok {
		return def, nil
	}
	return LoopDefinition{Name: "Loop", Prompt: "check", Schedule: "0 * * * *", Timezone: "UTC", Model: "codex:gpt-5", Enabled: true}, nil
}
func (f *fakeLoopFiles) Write(path, _, md string) error {
	lf := f.files[path]
	lf.Markdown = md
	lf.Version = "v2"
	f.files[path] = lf
	return nil
}
func (f *fakeLoopFiles) SetEnabled(path, _ string, enabled bool) error {
	lf := f.files[path]
	lf.Version = "v3"
	f.files[path] = lf
	if f.defs == nil {
		f.defs = map[string]LoopDefinition{}
	}
	f.defs[lf.Markdown] = LoopDefinition{Name: "Loop", Prompt: "check", Schedule: "0 * * * *", Timezone: "UTC", Model: "codex:gpt-5", Enabled: enabled}
	return nil
}
func (f *fakeLoopFiles) Remove(path, _ string) error {
	delete(f.files, path)
	return nil
}

func TestSchedulerLaunchCRUDLoopsAndCleanupDriver(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := newMemSchedRepo()

	sStore := &fakeSessionStore{sessions: map[domain.SessionID]domain.SessionSnapshot{}}
	mgr := app.NewManager(app.ManagerConfig{
		Repo:         sStore,
		Bus:          nopBus{},
		Runtimes:     stubRuntimeFactory{},
		ChatDefaults: fakeChatDefaults{d: app.ChatDefaults{Agent: domain.AgentNative}},
	})
	t.Cleanup(mgr.Close)

	// LaunchTask for normal project session, standalone chat, and error branches.
	sid, err := LaunchTask(ctx, mgr, app.ScheduledTask{
		ScheduledTaskInput: app.ScheduledTaskInput{Name: "Hourly", Prompt: "run tests", Cwd: "/repo", Agent: domain.AgentNative},
	}, nil)
	if err != nil || sid == "" {
		t.Fatalf("LaunchTask project = %q, %v", sid, err)
	}
	if _, err := LaunchTask(ctx, mgr, app.ScheduledTask{
		ScheduledTaskInput: app.ScheduledTaskInput{Name: "GoalClaude", Prompt: "x", Cwd: "/repo", Agent: domain.AgentClaude, Goal: true},
	}, nil); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("LaunchTask claude goal = %v", err)
	}
	if _, err := LaunchTask(ctx, mgr, app.ScheduledTask{
		ScheduledTaskInput: app.ScheduledTaskInput{Name: "WT", Prompt: "x", Cwd: "/repo", RunInWorktree: true},
	}, nil); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("LaunchTask nil worktrees = %v", err)
	}

	// ScheduledTasks CRUD + SaveExpected + Get + DeleteExpected + Loops.
	loops := &fakeLoopFiles{
		files: map[string]LoopFile{
			"/repo/.agents/loops/check.md": {
				Path:         "/repo/.agents/loops/check.md",
				Project:      true,
				LoopDocument: LoopDocument{Markdown: "# check", Version: "v1"},
			},
		},
		defs: map[string]LoopDefinition{},
	}
	svc := NewScheduledTasks(repo, func(ctx context.Context, task app.ScheduledTask) (domain.SessionID, error) {
		return LaunchTask(ctx, mgr, task, nil)
	}, fakeHistory{}, func() time.Time { return now }).WithLoopFiles(loops)

	if err := svc.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	created, err := svc.Save(ctx, "", app.ScheduledTaskInput{
		Name: "Daily check", Prompt: "check status", Cwd: "/repo", Agent: domain.AgentNative, Enabled: true,
		Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 9 * * *", Timezone: "UTC"},
	})
	if err != nil || created.ID == "" {
		t.Fatalf("Save = %+v, %v", created, err)
	}
	got, err := svc.Get(ctx, created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	wrongRev := int64(99)
	if _, err := svc.SaveExpected(ctx, created.ID, &wrongRev, created.ScheduledTaskInput); !errors.Is(err, app.ErrScheduledTaskChanged) {
		t.Fatalf("SaveExpected conflict = %v", err)
	}
	if err := svc.DeleteExpected(ctx, created.ID, &wrongRev); !errors.Is(err, app.ErrScheduledTaskChanged) {
		t.Fatalf("DeleteExpected conflict = %v", err)
	}
	if err := svc.DeleteExpected(ctx, created.ID, &created.Revision); err != nil {
		t.Fatalf("DeleteExpected ok = %v", err)
	}

	// SyncLoops + LoopDocument + SaveLoopDocument + SetLoopEnabled + DeleteLoop.
	synced, err := svc.SyncLoops(ctx, "/repo")
	if err != nil || len(synced) == 0 {
		t.Fatalf("SyncLoops = %+v, %v", synced, err)
	}
	loopID := synced[0].ID
	doc, err := svc.LoopDocument(ctx, loopID)
	if err != nil || doc.Version != "v1" {
		t.Fatalf("LoopDocument = %+v, %v", doc, err)
	}
	if err := svc.SaveLoopDocument(ctx, loopID, "v1", "# updated"); err != nil {
		t.Fatalf("SaveLoopDocument = %v", err)
	}
	if err := svc.SetLoopEnabled(ctx, loopID, "v2", false); err != nil {
		t.Fatalf("SetLoopEnabled = %v", err)
	}
	if err := svc.DeleteLoop(ctx, loopID, "v2"); err != nil {
		t.Fatalf("DeleteLoop = %v", err)
	}

	// NewWorktreeCleanupDriver(nil) returns nil; result classifier branches.
	if d := NewWorktreeCleanupDriver(nil); d != nil {
		t.Fatalf("NewWorktreeCleanupDriver(nil) = %v", d)
	}
	if st, _, err := scheduledWorktreeResult(domain.ErrSessionBusy); err != nil || st != "waiting" {
		t.Fatalf("busy result = %q %v", st, err)
	}
	if st, _, err := scheduledWorktreeResult(app.ErrWorktreeDirty); err != nil || st != "retained" {
		t.Fatalf("dirty result = %q %v", st, err)
	}
	if _, _, err := scheduledWorktreeResult(errors.New("boom")); err == nil {
		t.Fatal("expected boom error")
	}
}

type schedGitStub struct {
	app.GitRepo
	top          string
	addWT        domain.Worktree
	checkErr     error
	pruneOK      bool
	pruneErr     error
	removeErr    error
	recordedRuns []string
}

func (g *schedGitStub) Toplevel(context.Context, string) (string, error) { return g.top, nil }
func (g *schedGitStub) AddWorktree(_ context.Context, repo, path, branch string) (domain.Worktree, error) {
	wt := g.addWT
	if wt.Path == "" {
		_ = os.MkdirAll(path, 0o755)
		wt = domain.Worktree{Repo: repo, Path: path, Branch: branch, Base: "abc1234"}
	}
	return wt, nil
}
func (g *schedGitStub) DeleteBranch(context.Context, string, string) error { return nil }
func (g *schedGitStub) RemoveWorktree(context.Context, domain.Worktree, bool) error {
	return g.removeErr
}
func (g *schedGitStub) Changes(context.Context, string) ([]app.FileChange, error) { return nil, nil }
func (g *schedGitStub) FileDiff(context.Context, string, string) (string, error)  { return "", nil }
func (g *schedGitStub) RecordScheduledWorktree(_ context.Context, _ domain.Worktree, runID string) error {
	g.recordedRuns = append(g.recordedRuns, runID)
	return nil
}
func (g *schedGitStub) CheckScheduledWorktree(context.Context, domain.Worktree, string) error {
	return g.checkErr
}
func (g *schedGitStub) PruneScheduledWorktreeBranch(context.Context, domain.Worktree) (bool, error) {
	return g.pruneOK, g.pruneErr
}

type schedFoldersStub struct{ exists map[string]bool }

func (f schedFoldersStub) FolderExists(path string) (bool, error) { return f.exists[path], nil }
func (f schedFoldersStub) CreateChatFolder(_ context.Context, id domain.SessionID) (string, error) {
	return "/chat/" + string(id), nil
}
func (f schedFoldersStub) ChatFolderKey(string) domain.SessionID                    { return "" }
func (f schedFoldersStub) RemoveChatFolder(context.Context, domain.SessionID) error { return nil }

func TestSchedulerLaunchWorktreeCleanupAndDispatch(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := newMemSchedRepo()
	sStore := &fakeSessionStore{sessions: map[domain.SessionID]domain.SessionSnapshot{}}
	mgr := app.NewManager(app.ManagerConfig{
		Repo:         sStore,
		Bus:          nopBus{},
		Runtimes:     stubRuntimeFactory{},
		ChatDefaults: fakeChatDefaults{d: app.ChatDefaults{Agent: domain.AgentNative, Model: "codex:gpt-5", Effort: "high"}},
		ChatFolders:  schedFoldersStub{},
	})
	t.Cleanup(mgr.Close)

	// LaunchTask standalone chat uses ChatDefaults.
	chatID, err := LaunchTask(ctx, mgr, app.ScheduledTask{
		ScheduledTaskInput: app.ScheduledTaskInput{Name: "ChatTask", Prompt: "hello", Cwd: ""},
	}, nil)
	if err != nil || chatID == "" {
		t.Fatalf("LaunchTask chat = %q, %v", chatID, err)
	}
	// LaunchTask with model + permissionMode on project cwd.
	projID, err := LaunchTask(ctx, mgr, app.ScheduledTask{
		PermissionMode: "read-only",
		ScheduledTaskInput: app.ScheduledTaskInput{
			Name: "ModelTask", Prompt: "run", Cwd: "/repo", Agent: domain.AgentNative,
			Model: "codex:gpt-5", Effort: "medium",
		},
	}, nil)
	if err != nil || projID == "" {
		t.Fatalf("LaunchTask model/perm = %q, %v", projID, err)
	}

	// LaunchTask in worktree + WorktreeCleanupDriver full cycle.
	wtRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wtPath := filepath.Join(wtRoot, "wt-sched")
	git := &schedGitStub{top: "/repo", pruneOK: true}
	folders := schedFoldersStub{exists: map[string]bool{"/repo": true}}
	worktrees := app.NewWorktrees(app.WorktreesConfig{
		Sessions: mgr, Git: git, Folders: folders, Root: wtRoot,
	})
	driver := NewWorktreeCleanupDriver(worktrees)

	svc := NewScheduledTasks(repo, func(lctx context.Context, task app.ScheduledTask) (domain.SessionID, error) {
		return LaunchTask(lctx, mgr, task, worktrees)
	}, fakeHistory{}, func() time.Time { return now }).WithWorktreeCleanup(driver)

	// Launch with CleanupWorktree without tracker in ctx fails with ErrInvalidScheduledTask.
	if _, err := LaunchTask(ctx, mgr, app.ScheduledTask{
		ScheduledTaskInput: app.ScheduledTaskInput{
			Name: "WTNoTrack", Prompt: "hi", Cwd: "/repo", Agent: domain.AgentNative,
			RunInWorktree: true, CleanupWorktree: true,
		},
	}, worktrees); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("LaunchTask without tracker = %v", err)
	}

	// Launch with worktreeTracker in ctx records cleanup job.
	trackCtx := context.WithValue(ctx, scheduledWorktreeTrackerKey{}, svc.worktreeTracker("run-1"))
	wtSessID, err := LaunchTask(trackCtx, mgr, app.ScheduledTask{
		ScheduledTaskInput: app.ScheduledTaskInput{
			Name: "WTTrack", Prompt: "hi", Cwd: "/repo", Agent: domain.AgentNative,
			RunInWorktree: true, CleanupWorktree: true,
		},
	}, worktrees)
	if err != nil || wtSessID == "" {
		t.Fatalf("LaunchTask with tracker = %q, %v", wtSessID, err)
	}
	wtSnap, err := mgr.GetSession(ctx, wtSessID)
	if err != nil || wtSnap.Worktree == nil {
		t.Fatalf("wtSnap = %+v, %v", wtSnap, err)
	}
	// Wait for launched session to settle idle.
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		snap, err := mgr.GetSession(ctx, wtSessID)
		if err == nil && snap.Status == domain.StatusIdle {
			wtSnap = snap
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	folders.exists[wtSnap.Worktree.Path] = true

	// RecordScheduledWorktree rejects non-scheduled branch.
	if err := driver.RecordScheduledWorktree(ctx, domain.Worktree{Repo: "/repo", Path: wtPath, Branch: "chamber/feature"}, "r1"); !errors.Is(err, app.ErrScheduledWorktreeChanged) {
		t.Fatalf("RecordScheduledWorktree non-scheduled = %v", err)
	}
	// CleanScheduledWorktree removes idle scheduled worktree (pruned=true, pruned=false, pruneErr).
	job := app.ScheduledWorktreeCleanup{RunID: "run-1", SessionID: wtSessID, Worktree: *wtSnap.Worktree, Status: "pending"}
	// Shared session in same worktree triggers retained.
	sharedSnap, err := mgr.CreateSession(ctx, domain.AgentNative, wtSnap.Worktree.Path)
	if err != nil {
		t.Fatal(err)
	}
	if st, _, err := driver.CleanScheduledWorktree(ctx, job); err != nil || st != "retained" {
		t.Fatalf("CleanScheduledWorktree shared = %q, %v", st, err)
	}
	if _, err := mgr.ArchiveSession(ctx, sharedSnap.ID); err != nil {
		t.Fatal(err)
	}

	git.pruneOK = false
	if st, note, err := driver.CleanScheduledWorktree(ctx, job); err != nil || st != "removed" || note == "" {
		t.Fatalf("CleanScheduledWorktree branch retained = %q %q %v", st, note, err)
	}
	// Fresh worktree session to test pruneErr.
	wt2, err := LaunchTask(trackCtx, mgr, app.ScheduledTask{
		ScheduledTaskInput: app.ScheduledTaskInput{
			Name: "WT2", Prompt: "hi", Cwd: "/repo", Agent: domain.AgentNative,
			RunInWorktree: true, CleanupWorktree: true,
		},
	}, worktrees)
	if err != nil {
		t.Fatal(err)
	}
	var wt2Snap domain.SessionSnapshot
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if snap, err := mgr.GetSession(ctx, wt2); err == nil && snap.Status == domain.StatusIdle {
			wt2Snap = snap
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	folders.exists[wt2Snap.Worktree.Path] = true
	job2 := app.ScheduledWorktreeCleanup{RunID: "run-1", SessionID: wt2, Worktree: *wt2Snap.Worktree, Status: "pending"}
	git.pruneErr = errors.New("branch locked")
	if st, note, err := driver.CleanScheduledWorktree(ctx, job2); err != nil || st != "removed" || note == "" {
		t.Fatalf("CleanScheduledWorktree pruneErr = %q %q %v", st, note, err)
	}
	// Fresh worktree session to test missing folder (pending -> retained, removing -> removed).
	wt3, err := LaunchTask(trackCtx, mgr, app.ScheduledTask{
		ScheduledTaskInput: app.ScheduledTaskInput{
			Name: "WT3", Prompt: "hi", Cwd: "/repo", Agent: domain.AgentNative,
			RunInWorktree: true, CleanupWorktree: true,
		},
	}, worktrees)
	if err != nil {
		t.Fatal(err)
	}
	var wt3Snap domain.SessionSnapshot
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if snap, err := mgr.GetSession(ctx, wt3); err == nil && snap.Status == domain.StatusIdle {
			wt3Snap = snap
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	git.pruneErr = nil
	git.pruneOK = true
	folders.exists[wt3Snap.Worktree.Path] = false
	job3 := app.ScheduledWorktreeCleanup{RunID: "run-1", SessionID: wt3, Worktree: *wt3Snap.Worktree, Status: "pending"}
	if st, _, err := driver.CleanScheduledWorktree(ctx, job3); err != nil || st != "retained" {
		t.Fatalf("CleanScheduledWorktree missing folder pending = %q, %v", st, err)
	}
	job3.Status = "removing"
	if st, _, err := driver.CleanScheduledWorktree(ctx, job3); err != nil || st != "removed" {
		t.Fatalf("CleanScheduledWorktree missing folder removing = %q, %v", st, err)
	}

	// Restore migrates cron task with ScheduleVersion < 1, and dispatchDue dispatches due task.
	pastTask := app.ScheduledTask{
		ID:              "due-1",
		ScheduleVersion: 0,
		NextAt:          now.Add(-time.Minute),
		ScheduledTaskInput: app.ScheduledTaskInput{
			Name: "DueTask", Prompt: "go", Cwd: "/repo", Agent: domain.AgentNative, Enabled: true,
			Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *", Timezone: "UTC"},
		},
	}
	futureCron := app.ScheduledTask{
		ID:              "mig-1",
		ScheduleVersion: 0,
		NextAt:          now.Add(2 * time.Hour),
		ScheduledTaskInput: app.ScheduledTaskInput{
			Name: "MigTask", Prompt: "go", Cwd: "/repo", Agent: domain.AgentNative, Enabled: true,
			Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *", Timezone: "UTC"},
		},
	}
	_ = repo.SaveScheduledTask(ctx, pastTask)
	_ = repo.SaveScheduledTask(ctx, futureCron)
	if err := svc.Restore(ctx); err != nil {
		t.Fatalf("Restore migrate = %v", err)
	}
	if _, err := svc.dispatchDue(ctx, pastTask, now); err != nil {
		t.Fatalf("dispatchDue = %v", err)
	}
	// processScheduledWorktreeCleanups drains queued cleanups.
	if err := svc.processScheduledWorktreeCleanups(ctx); err != nil {
		t.Fatalf("processScheduledWorktreeCleanups = %v", err)
	}
}

func TestSchedulerValidationLoopsAndRunNowEdges(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := newMemSchedRepo()
	svc := NewScheduledTasks(repo, func(context.Context, app.ScheduledTask) (domain.SessionID, error) {
		return "sess-1", nil
	}, fakeHistory{}, func() time.Time { return now })

	// Save validation branches: empty name, empty prompt, bad schedule, negative budget, worktree+targetSession, claude+goal, etc.
	for _, in := range []app.ScheduledTaskInput{
		{Name: "", Prompt: "p", Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *"}},
		{Name: "n", Prompt: "", Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *"}},
		{Name: "n", Prompt: "p", Schedule: domain.TaskSchedule{Kind: "bogus"}},
		{Name: "n", Prompt: "p", Goal: true, Agent: domain.AgentClaude, Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *"}},
		{Name: "n", Prompt: "p", Goal: true, TokenBudget: -1, Agent: domain.AgentNative, Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *"}},
		{Name: "n", Prompt: "p", RunInWorktree: true, Cwd: "", Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *"}},
		{Name: "n", Prompt: "p", RunInWorktree: true, Cwd: "/repo", TargetSessionID: "s1", Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *"}},
		{Name: "n", Prompt: "p", CleanupWorktree: true, RunInWorktree: false, Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *"}},
		{Name: "n", Prompt: "p", TargetSessionID: "s1", Agent: domain.AgentClaude, Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *"}},
		{Name: "n", Prompt: "p", Agent: "bogus", Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *"}},
	} {
		if _, err := svc.Save(ctx, "", in); err == nil {
			t.Errorf("Save(%+v) = nil, want error", in)
		}
	}

	// SyncLoops without loop files returns ErrScheduledTaskMissing.
	if _, err := svc.SyncLoops(ctx, "/repo"); !errors.Is(err, app.ErrScheduledTaskMissing) {
		t.Fatalf("SyncLoops nil loops = %v", err)
	}

	// Loops with shadowed name, parse error update, plan/custom agent, and manual RunNow.
	loops := &fakeLoopFiles{
		files: map[string]LoopFile{
			"/repo/.agents/loops/a.md": {Path: "/repo/.agents/loops/a.md", Project: false, LoopDocument: LoopDocument{Markdown: "m1", Version: "v1"}},
			"/repo/.agents/loops/b.md": {Path: "/repo/.agents/loops/b.md", Project: true, LoopDocument: LoopDocument{Markdown: "m2", Version: "v1"}},
			"/repo/.agents/loops/c.md": {Path: "/repo/.agents/loops/c.md", Project: false, LoopDocument: LoopDocument{Markdown: "m3", Version: "v1"}},
		},
		defs: map[string]LoopDefinition{
			"m1": {Name: "Dup", Prompt: "check", Schedule: "0 * * * *", Timezone: "UTC", Agent: "plan", Model: "openrouter/anthropic/claude-3.7", Enabled: true},
			"m2": {Name: "Dup", Prompt: "check2", Schedule: "0 * * * *", Timezone: "UTC", Agent: "claude", Model: "anthropic/sonnet", Enabled: true},
			"m3": {Name: "Third", Prompt: "check3", Schedule: "0 * * * *", Timezone: "UTC", Agent: "", Model: "codex/gpt-5", Enabled: false},
		},
	}
	svc.WithLoopFiles(loops)
	synced, err := svc.SyncLoops(ctx, "/repo")
	if err != nil || len(synced) < 2 {
		t.Fatalf("SyncLoops multi = %+v, %v", synced, err)
	}
	// Editing a loop task directly via Save is rejected with ErrInvalidScheduledTask.
	if _, err := svc.Save(ctx, synced[0].ID, synced[0].ScheduledTaskInput); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("Save on loop task = %v", err)
	}
	if err := svc.Delete(ctx, synced[0].ID); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("Delete on loop task = %v", err)
	}
	// RunNow on loop task exercises refreshLoopForManualRun + dispatch.
	for _, st := range synced {
		if st.Loop != nil && !st.Loop.Shadowed {
			_, _ = svc.RunNow(ctx, st.ID, st.Loop.Version)
			break
		}
	}
	// Missing loop operations return ErrScheduledTaskMissing.
	if _, err := svc.LoopDocument(ctx, "missing"); !errors.Is(err, app.ErrScheduledTaskMissing) {
		t.Fatalf("LoopDocument missing = %v", err)
	}
	if err := svc.SaveLoopDocument(ctx, "missing", "v1", "x"); !errors.Is(err, app.ErrScheduledTaskMissing) {
		t.Fatalf("SaveLoopDocument missing = %v", err)
	}
	if err := svc.SetLoopEnabled(ctx, "missing", "v1", true); !errors.Is(err, app.ErrScheduledTaskMissing) {
		t.Fatalf("SetLoopEnabled missing = %v", err)
	}
	if err := svc.DeleteLoop(ctx, "missing", "v1"); !errors.Is(err, app.ErrScheduledTaskMissing) {
		t.Fatalf("DeleteLoop missing = %v", err)
	}
	// Update loop file to invalid definition to hit error retention path in loopFromFile.
	loops.files["/repo/.agents/loops/c.md"] = LoopFile{Path: "/repo/.agents/loops/c.md", LoopDocument: LoopDocument{Markdown: "bad-md", Version: "v2"}}
	loops.defs["bad-md"] = LoopDefinition{Name: "Third", Prompt: "p", Schedule: "0 * * * *", Model: "invalid-no-slash"}
	if _, err := svc.SyncLoops(ctx, "/repo"); err != nil {
		t.Fatalf("SyncLoops bad update = %v", err)
	}
}

func TestSchedulerTargetSessionAndOneTimeValidation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := newMemSchedRepo()
	sStore := &fakeSessionStore{sessions: map[domain.SessionID]domain.SessionSnapshot{
		"root":  {ID: "root", Agent: domain.AgentNative, Cwd: "/repo", Status: domain.StatusIdle},
		"child": {ID: "child", ParentID: "root", Agent: domain.AgentNative, Cwd: "/repo", Status: domain.StatusIdle},
	}}
	mgr := app.NewManager(app.ManagerConfig{Repo: sStore, Bus: nopBus{}, Runtimes: stubRuntimeFactory{}})
	t.Cleanup(mgr.Close)
	queue := app.NewMessageQueue(ctx, mgr, nil)
	svc := NewScheduledTasks(repo, func(context.Context, app.ScheduledTask) (domain.SessionID, error) {
		return "root", nil
	}, fakeHistory{}, func() time.Time { return now }).WithMessageQueue(queue)

	// TargetSessionID validation branches.
	if _, err := svc.Save(ctx, "", app.ScheduledTaskInput{
		Name: "EffortNoModel", Prompt: "go", TargetSessionID: "root", Effort: "high", Enabled: true,
		Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *", Timezone: "UTC"},
	}); !errors.Is(err, domain.ErrInvalidModel) {
		t.Fatalf("Effort without model = %v", err)
	}
	if _, err := svc.Save(ctx, "", app.ScheduledTaskInput{
		Name: "GoalChild", Prompt: "go", TargetSessionID: "child", Goal: true, Enabled: true,
		Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *", Timezone: "UTC"},
	}); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("Goal on child session = %v", err)
	}
	if _, err := svc.Save(ctx, "", app.ScheduledTaskInput{
		Name: "PastOnce", Prompt: "go", Cwd: "/repo", Enabled: true,
		Schedule: domain.TaskSchedule{Kind: "once", At: now.Add(-time.Hour)},
	}); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("Past once task = %v", err)
	}
	// Valid TargetSessionID task (disabled -> NextAt zero) + valid TargetSessionID task (enabled).
	tDis, err := svc.Save(ctx, "", app.ScheduledTaskInput{
		Name: "DisabledTarget", Prompt: "go", TargetSessionID: "root", Enabled: false,
		Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *", Timezone: "UTC"},
	})
	if err != nil || !tDis.NextAt.IsZero() || tDis.Cwd != "/repo" {
		t.Fatalf("DisabledTarget = %+v, %v", tDis, err)
	}
	// SaveExpected update on existing non-loop task.
	tUpd, err := svc.SaveExpected(ctx, tDis.ID, &tDis.Revision, app.ScheduledTaskInput{
		Name: "EnabledTarget", Prompt: "go2", TargetSessionID: "root", Enabled: true,
		Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *", Timezone: "UTC"},
	})
	if err != nil || tUpd.NextAt.IsZero() {
		t.Fatalf("SaveExpected update = %+v, %v", tUpd, err)
	}
	// Missing task on update returns ErrScheduledTaskMissing.
	if _, err := svc.Save(ctx, "no-such-id", tDis.ScheduledTaskInput); !errors.Is(err, app.ErrScheduledTaskMissing) {
		t.Fatalf("Save missing id = %v", err)
	}
}

type nopMsgQueueRepo struct{}

func (nopMsgQueueRepo) AddQueuedMessage(context.Context, domain.SessionID, app.QueuedMessage) error {
	return nil
}
func (nopMsgQueueRepo) ListQueuedMessages(context.Context, domain.SessionID) ([]app.QueuedMessage, error) {
	return nil, nil
}
func (nopMsgQueueRepo) TakeQueuedMessage(context.Context, domain.SessionID, string) (*app.QueuedMessage, error) {
	return nil, nil
}
func (nopMsgQueueRepo) ClaimQueuedMessage(context.Context, domain.SessionID) (*app.QueuedMessage, error) {
	return nil, nil
}
func (nopMsgQueueRepo) FinishQueuedMessage(context.Context, domain.SessionID, string, app.QueueState, string) error {
	return nil
}
func (nopMsgQueueRepo) RecoverQueuedMessages(context.Context) error                  { return nil }
func (nopMsgQueueRepo) QueuedSessionIDs(context.Context) ([]domain.SessionID, error) { return nil, nil }
func (nopMsgQueueRepo) ScheduledMessageCurrent(context.Context, domain.SessionID, string, string) (bool, error) {
	return true, nil
}
func (nopMsgQueueRepo) CancelScheduledMessages(context.Context, domain.SessionID, string) (bool, error) {
	return false, nil
}

func TestSchedulerDispatchExistingAndCleanupErrors(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	repo := newMemSchedRepo()
	sStore := &fakeSessionStore{sessions: map[domain.SessionID]domain.SessionSnapshot{
		"root": {ID: "root", Agent: domain.AgentNative, Cwd: "/repo", Status: domain.StatusIdle},
	}}
	mgr := app.NewManager(app.ManagerConfig{Repo: sStore, Bus: nopBus{}, Runtimes: stubRuntimeFactory{}})
	t.Cleanup(mgr.Close)
	queue := app.NewMessageQueue(ctx, mgr, nopMsgQueueRepo{})

	failLaunch := false
	svc := NewScheduledTasks(repo, func(context.Context, app.ScheduledTask) (domain.SessionID, error) {
		if failLaunch {
			return "", errors.New("launch failed")
		}
		return "root", nil
	}, fakeHistory{}, func() time.Time { return now }).WithMessageQueue(queue)

	// Dispatch existing-session task with mismatched Cwd records failed run.
	taskMoved := app.ScheduledTask{
		ID: "moved-1",
		ScheduledTaskInput: app.ScheduledTaskInput{
			Name: "Moved", Prompt: "go", Cwd: "/other", TargetSessionID: "root", Enabled: true,
			Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *", Timezone: "UTC"},
		},
	}
	run, err := svc.dispatch(ctx, taskMoved, app.ScheduledRun{ID: "r-moved", TaskID: taskMoved.ID}, now.Add(time.Hour))
	if err != nil || run.Status != "failed" {
		t.Fatalf("dispatch moved = %+v, %v", run, err)
	}
	// Dispatch existing-session task with matching Cwd queues cleanly.
	taskOK := taskMoved
	taskOK.ID, taskOK.Cwd = "ok-1", "/repo"
	run2, err := svc.dispatch(ctx, taskOK, app.ScheduledRun{ID: "r-ok", TaskID: taskOK.ID}, now.Add(time.Hour))
	if err != nil || run2.Status != "queued" {
		t.Fatalf("dispatch queued = %+v, %v", run2, err)
	}
	// Dispatch new-session task with launch error records failed run.
	failLaunch = true
	taskFail := app.ScheduledTask{
		ID: "fail-1",
		ScheduledTaskInput: app.ScheduledTaskInput{
			Name: "Fail", Prompt: "go", Cwd: "/repo", CleanupWorktree: true, Enabled: true,
			Schedule: domain.TaskSchedule{Kind: "cron", Cron: "0 * * * *", Timezone: "UTC"},
		},
	}
	run3, err := svc.dispatch(ctx, taskFail, app.ScheduledRun{ID: "r-fail", TaskID: taskFail.ID}, now.Add(time.Hour))
	if err != nil || run3.Status != "failed" {
		t.Fatalf("dispatch launch fail = %+v, %v", run3, err)
	}
	// Runs listing + WorktreeCleanupDriver with nil Folders returns unavailable error.
	if runs, err := svc.Runs(ctx, taskFail.ID); err != nil || len(runs) == 0 {
		t.Fatalf("Runs = %+v, %v", runs, err)
	}
	noFoldersWT := app.NewWorktrees(app.WorktreesConfig{Sessions: mgr, Git: &schedGitStub{top: "/repo"}})
	noFoldersDriver := NewWorktreeCleanupDriver(noFoldersWT)
	if err := noFoldersDriver.RecordScheduledWorktree(ctx, domain.Worktree{}, "r1"); err == nil {
		t.Fatal("expected unavailable error from RecordScheduledWorktree without folders")
	}
	if _, _, err := noFoldersDriver.CleanScheduledWorktree(ctx, app.ScheduledWorktreeCleanup{}); err == nil {
		t.Fatal("expected unavailable error from CleanScheduledWorktree without folders")
	}
	// PreviewCron valid & invalid + Tick + Watch cancel.
	if times, err := svc.PreviewCron("job", "/repo", "0 * * * *", "UTC"); err != nil || len(times) == 0 {
		t.Fatalf("PreviewCron = %+v, %v", times, err)
	}
	if _, err := svc.PreviewCron("job", "/repo", "invalid cron", "UTC"); err == nil {
		t.Fatal("expected PreviewCron error")
	}
	if err := svc.Tick(ctx); err != nil {
		t.Fatalf("Tick = %v", err)
	}
	wctx, wcancel := context.WithCancel(ctx)
	wcancel()
	svc.Watch(wctx, time.Millisecond, nil)
	// Loop re-enable from disabled hits NextAt recompute, and RunNow with wrong version hits version conflict.
	loops := &fakeLoopFiles{
		files: map[string]LoopFile{
			"/repo/.agents/loops/toggle.md": {Path: "/repo/.agents/loops/toggle.md", Project: true, LoopDocument: LoopDocument{Markdown: "t1", Version: "v1"}},
		},
		defs: map[string]LoopDefinition{
			"t1": {Name: "Toggle", Prompt: "check", Schedule: "0 * * * *", Timezone: "UTC", Model: "codex:gpt-5", Enabled: false},
		},
	}
	svc.WithLoopFiles(loops)
	list, err := svc.SyncLoops(ctx, "/repo")
	if err != nil || len(list) == 0 {
		t.Fatalf("SyncLoops toggle = %+v, %v", list, err)
	}
	var toggleID string
	for _, item := range list {
		if item.Name == "Toggle" {
			toggleID = item.ID
		}
	}
	if err := svc.SetLoopEnabled(ctx, toggleID, "v1", true); err != nil {
		t.Fatalf("SetLoopEnabled true = %v", err)
	}
	if _, err := svc.RunNow(ctx, toggleID, "stale-version"); !errors.Is(err, app.ErrScheduledTaskChanged) {
		t.Fatalf("RunNow stale loop version = %v", err)
	}
	// scheduledWorktreeIdle rejects missing session and running terminal in worktree.
	wt := app.NewWorktrees(app.WorktreesConfig{
		Sessions:  mgr,
		Git:       &schedGitStub{top: "/repo"},
		Terminals: busyTerminalList{{ID: "term1", Cwd: "/busy-repo", Status: domain.TerminalRunning}},
	})
	drv := NewWorktreeCleanupDriver(wt)
	if err := drv.scheduledWorktreeIdle(ctx, "missing", "/repo"); err == nil {
		t.Fatal("expected missing session error")
	}
	sStore.mu.Lock()
	sStore.sessions["busy"] = domain.SessionSnapshot{ID: "busy", Agent: domain.AgentNative, Cwd: "/busy-repo", Status: domain.StatusIdle}
	sStore.mu.Unlock()
	if err := drv.scheduledWorktreeIdle(ctx, "busy", "/busy-repo"); !errors.Is(err, domain.ErrSessionBusy) {
		t.Fatalf("busy terminal idle check = %v", err)
	}
}

type busyTerminalList []domain.Terminal

func (b busyTerminalList) List() []domain.Terminal { return b }
func (b busyTerminalList) CloseWithin(string) int  { return 0 }

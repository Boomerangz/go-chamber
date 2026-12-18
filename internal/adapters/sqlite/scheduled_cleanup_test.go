package sqlite

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/adapters/git"
	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/scheduler"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type scheduledCleanupProbe struct {
	seen []app.ScheduledWorktreeCleanup
}

func scheduledCleanupProject(t *testing.T) string {
	t.Helper()
	ctx := t.Context()
	project := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=Tests", "-c", "user.email=tests@example.test", "commit", "--allow-empty", "-qm", "base"},
	} {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return project
}

func TestScheduledCleanupReconcilesWorktreeAlreadyRemovedOnRestart(t *testing.T) {
	ctx := t.Context()
	store := openTest(t)
	project := scheduledCleanupProject(t)
	gitRepo := git.Repo{}
	root := t.TempDir()
	manager := func() *app.Manager {
		return app.NewManager(app.ManagerConfig{Repo: store.Sessions(), Bus: hub.New(), Folders: fsys.Reader{}})
	}
	before := manager()
	t.Cleanup(before.Close)
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: before, Git: gitRepo, Root: root, Folders: fsys.Reader{}})
	session, err := worktrees.CreateFromBranch(ctx, domain.AgentNative, project, "scheduled-recovery", "")
	if err != nil {
		t.Fatal(err)
	}
	const runID = "interrupted-during-removal"
	wt := *session.Worktree
	if err := scheduler.NewWorktreeCleanupDriver(worktrees).RecordScheduledWorktree(ctx, wt, runID); err != nil {
		t.Fatal(err)
	}
	job := app.ScheduledWorktreeCleanup{RunID: runID, SessionID: session.ID, Worktree: wt, Status: "removing"}
	if err := store.ScheduledTasks().SaveScheduledWorktreeCleanup(ctx, job); err != nil {
		t.Fatal(err)
	}
	// Simulate a stop after Git removed the directory and before the manager saved Removed.
	if err := gitRepo.RemoveWorktree(ctx, wt, false); err != nil {
		t.Fatal(err)
	}
	after := manager()
	t.Cleanup(after.Close)
	worktrees = app.NewWorktrees(app.WorktreesConfig{Sessions: after, Git: gitRepo, Root: root, Folders: fsys.Reader{}})
	service := scheduler.NewScheduledTasks(store.ScheduledTasks(), nil, nil, time.Now).WithWorktreeCleanup(scheduler.NewWorktreeCleanupDriver(worktrees))
	if err := service.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := service.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	stored, err := store.Sessions().Get(ctx, session.ID)
	if err != nil || stored.Worktree == nil || !stored.Worktree.Removed {
		t.Fatalf("stored session = %+v, %v", stored, err)
	}
	if _, err := os.Stat(wt.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed checkout stat: %v", err)
	}
	pending, err := store.ScheduledTasks().PendingScheduledWorktreeCleanups(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending cleanup = %+v, %v", pending, err)
	}
}

func TestScheduledCleanupRetainsWorktreeSharedWithAnActiveSession(t *testing.T) {
	ctx := t.Context()
	store := openTest(t)
	project := scheduledCleanupProject(t)
	manager := app.NewManager(app.ManagerConfig{Repo: store.Sessions(), Bus: hub.New(), Folders: fsys.Reader{}})
	t.Cleanup(manager.Close)
	worktrees := app.NewWorktrees(app.WorktreesConfig{
		Sessions: manager, Git: git.Repo{}, Root: t.TempDir(), Folders: fsys.Reader{},
	})
	owner, err := worktrees.CreateFromBranch(ctx, domain.AgentNative, project, "scheduled-shared", "")
	if err != nil {
		t.Fatal(err)
	}
	job := app.ScheduledWorktreeCleanup{
		RunID: "run-shared", SessionID: owner.ID, Worktree: *owner.Worktree, Status: "waiting",
	}
	cleanup := scheduler.NewWorktreeCleanupDriver(worktrees)
	if err := cleanup.RecordScheduledWorktree(ctx, job.Worktree, job.RunID); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(job.Worktree.Path, "src")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	reader, err := manager.CreateSession(ctx, domain.AgentNative, nested)
	if err != nil {
		t.Fatal(err)
	}
	status, detail, err := cleanup.CleanScheduledWorktree(ctx, job)
	if err != nil || status != "retained" || detail != "another session uses this worktree" {
		t.Fatalf("cleanup with active reader = %q, %q, %v", status, detail, err)
	}
	if _, err := os.Stat(nested); err != nil {
		t.Fatalf("shared checkout was touched: %v", err)
	}
	if _, err := manager.ArchiveSession(ctx, reader.ID); err != nil {
		t.Fatal(err)
	}
	status, detail, err = cleanup.CleanScheduledWorktree(ctx, job)
	if err != nil || status != "removed" || detail != "" {
		t.Fatalf("cleanup with archived reader = %q, %q, %v", status, detail, err)
	}
	if _, err := os.Stat(job.Worktree.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed checkout stat: %v", err)
	}
	stored, err := store.Sessions().Get(ctx, owner.ID)
	if err != nil || stored.Worktree == nil || !stored.Worktree.Removed {
		t.Fatalf("stored session = %+v, %v", stored, err)
	}
}

func (*scheduledCleanupProbe) RecordScheduledWorktree(context.Context, domain.Worktree, string) error {
	return nil
}

func (p *scheduledCleanupProbe) CleanScheduledWorktree(_ context.Context, job app.ScheduledWorktreeCleanup) (string, string, error) {
	p.seen = append(p.seen, job)
	return "removed", "", nil
}

func TestScheduledWorktreeCleanupResumesAfterServerRestart(t *testing.T) {
	ctx := t.Context()
	db := filepath.Join(t.TempDir(), "cleanup.db")
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	repo := store.ScheduledTasks()
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	task := app.ScheduledTask{ID: "task", ScheduledTaskInput: app.ScheduledTaskInput{
		Name: "Report", Prompt: "Write a report", Cwd: "/repo", RunInWorktree: true, CleanupWorktree: true,
	}}
	if err := repo.SaveScheduledTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	task.Revision = 1
	run := app.ScheduledRun{ID: "run", TaskID: task.ID, StartedAt: now, Status: "dispatching"}
	if claimed, err := repo.ClaimScheduledRun(ctx, task, &run, time.Time{}); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	job := app.ScheduledWorktreeCleanup{RunID: run.ID, SessionID: "worker", Status: "waiting", Worktree: domain.Worktree{
		Repo: "/repo", Path: "/worktrees/report", Branch: "chamber/scheduled-report", Base: "base",
	}}
	if err := repo.SaveScheduledWorktreeCleanup(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo = store.ScheduledTasks()
	probe := &scheduledCleanupProbe{}
	service := scheduler.NewScheduledTasks(repo, nil, nil, func() time.Time { return now }).WithWorktreeCleanup(probe)
	if err := service.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := service.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(probe.seen) != 1 || probe.seen[0].SessionID != job.SessionID || probe.seen[0].Worktree != job.Worktree {
		t.Fatalf("processed jobs = %+v", probe.seen)
	}
	runs, err := service.Runs(ctx, task.ID)
	if err != nil || len(runs) != 1 || runs[0].Status != "interrupted" || runs[0].CleanupStatus != "removed" {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
}

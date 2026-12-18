package sqlite

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/scheduler"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestProjectLoopNeedsApprovalAgainBeforeDispatchingAnEditedPrompt(t *testing.T) {
	ctx := t.Context()
	project := canonicalTestFolder(t)
	const original = "---\nname: Weekly report\nschedule: '0 9 * * MON-FRI'\nmodel: test/native\nagent: plan\ntimezone: UTC\nenabled: true\n---\nReport on recent changes.\n"
	file := writeLoopFile(t, project, "weekly.md", original)
	now := time.Date(2026, 12, 4, 8, 59, 0, 0, time.UTC)
	var launched []app.ScheduledTask
	repo := openTest(t).ScheduledTasks()
	launcher := func(_ context.Context, task app.ScheduledTask) (domain.SessionID, error) {
		launched = append(launched, task)
		return "loop-session", nil
	}
	scheduler := scheduler.NewScheduledTasks(repo, launcher, nil, func() time.Time { return now }).WithLoopFiles(fsys.ScheduledLoops{})
	tasks, err := scheduler.SyncLoops(ctx, project)
	if err != nil || len(tasks) != 1 || tasks[0].Enabled || !tasks[0].NextAt.IsZero() {
		t.Fatalf("initial import = %+v, %v", tasks, err)
	}
	task := tasks[0]
	if task.Cwd != project || task.Model != "openrouter:test/native" || task.Agent != domain.AgentNative || task.PermissionMode != "read-only" {
		t.Fatalf("resolved loop = %+v", task)
	}
	if err := scheduler.SetLoopEnabled(ctx, task.ID, task.Loop.Version, true); err != nil {
		t.Fatal(err)
	}
	task, err = repo.GetScheduledTask(ctx, task.ID)
	if err != nil || !task.Enabled || !task.NextAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("enabled task = %+v, %v", task, err)
	}
	if err := os.WriteFile(file, []byte(original+"Include the release notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.SetLoopEnabled(ctx, task.ID, task.Loop.Version, true); !errors.Is(err, app.ErrScheduledTaskChanged) {
		t.Fatalf("stale approval = %v", err)
	}
	if _, err := scheduler.RunNow(ctx, task.ID, task.Loop.Version); !errors.Is(err, app.ErrScheduledTaskChanged) {
		t.Fatalf("stale run = %v", err)
	}
	now = task.NextAt
	if err := scheduler.Tick(ctx); err != nil || len(launched) != 0 {
		t.Fatalf("unapproved update launched %+v, %v", launched, err)
	}
	task, err = repo.GetScheduledTask(ctx, task.ID)
	if err != nil || task.Enabled || !task.NextAt.IsZero() || task.Prompt == "Report on recent changes." {
		t.Fatalf("updated task = %+v, %v", task, err)
	}
	if err := scheduler.SetLoopEnabled(ctx, task.ID, task.Loop.Version, true); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(0, 0, 3)
	if err := scheduler.Tick(ctx); err != nil || len(launched) != 1 || launched[0].Prompt != task.Prompt {
		t.Fatalf("approved update launched %+v, %v", launched, err)
	}
}

func TestProjectLoopShadowsPersonalLoopAndKeepsIdentityWhileEditing(t *testing.T) {
	ctx := t.Context()
	home, repository := canonicalTestFolder(t), canonicalTestFolder(t)
	project := filepath.Join(repository, "subdir")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	const head = "---\nname: Digest\nschedule: \"0 9 * * *\"\nmodel: test/native\nenabled: true\n---\n"
	writeLoopFile(t, home, "digest.md", head+"Personal digest")
	projectFile := writeLoopFile(t, repository, "digest.md", head+"Project digest")
	repo := openTest(t).ScheduledTasks()
	scheduler := scheduler.NewScheduledTasks(repo, nil, nil, time.Now).WithLoopFiles(fsys.ScheduledLoops{
		Home:     home,
		Toplevel: func(_ context.Context, _ string) (string, error) { return repository, nil },
	})
	tasks, err := scheduler.SyncLoops(ctx, project)
	if err != nil || len(tasks) != 1 || tasks[0].Enabled || tasks[0].Prompt != "Project digest" || tasks[0].Cwd != project {
		t.Fatalf("project override = %+v, %v", tasks, err)
	}
	original := tasks[0]
	if err := os.WriteFile(projectFile, []byte("---\n<<<<<<<\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tasks, err = scheduler.SyncLoops(ctx, project)
	if err != nil || len(tasks) != 1 || tasks[0].ID != original.ID || tasks[0].Prompt != original.Prompt {
		t.Fatalf("last valid definition = %+v, %v", tasks, err)
	}
	edit, err := scheduler.LoopDocument(ctx, original.ID)
	if err != nil || edit.Markdown != "---\n<<<<<<<\n" {
		t.Fatalf("current source = %+v, %v", edit, err)
	}
	if err := scheduler.SaveLoopDocument(ctx, original.ID, edit.Version, "---\nname: Project changes\nschedule: '0 9 * * *'\nmodel: test/native\n---\nA new prompt."); err != nil {
		t.Fatal(err)
	}
	tasks, err = scheduler.SyncLoops(ctx, project)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("rename = %+v, %v", tasks, err)
	}
	updated, err := repo.GetScheduledTask(ctx, original.ID)
	if err != nil || updated.Name != "Project changes" {
		t.Fatalf("rename changed identity = %+v, %v", updated, err)
	}
	if err := scheduler.DeleteLoop(ctx, updated.ID, updated.Loop.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(projectFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted source stat = %v", err)
	}
	tasks, err = scheduler.List(ctx)
	if err != nil || len(tasks) != 1 || !tasks[0].Enabled || tasks[0].Prompt != "Personal digest" || tasks[0].Cwd != project {
		t.Fatalf("remaining personal loop = %+v, %v", tasks, err)
	}
}

func TestLoopReconciliationRollsBackWhenARunChangesTheRevision(t *testing.T) {
	ctx := t.Context()
	repo := openTest(t).ScheduledTasks()
	project := canonicalTestFolder(t)
	const definition = "---\nname: %s\nschedule: '0 9 * * *'\nmodel: test/native\n---\nA report."
	writeLoopFile(t, project, "first.md", fmt.Sprintf(definition, "First"))
	writeLoopFile(t, project, "second.md", fmt.Sprintf(definition, "Second"))
	scheduler := scheduler.NewScheduledTasks(repo, nil, nil, time.Now).WithLoopFiles(fsys.ScheduledLoops{})
	tasks, err := scheduler.SyncLoops(ctx, project)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("initial tasks = %+v, %v", tasks, err)
	}
	update, stale := tasks[0], tasks[1]
	update.Name = "New name"
	current := stale
	if err := repo.SaveScheduledTask(ctx, current); err != nil {
		t.Fatal(err)
	}
	if err := repo.ApplyLoopChanges(ctx, []app.ScheduledTask{update}, []app.ScheduledTask{stale}); !errors.Is(err, app.ErrScheduledTaskChanged) {
		t.Fatalf("stale removal = %v", err)
	}
	stored, err := repo.GetScheduledTask(ctx, update.ID)
	if err != nil || stored.Name != tasks[0].Name || stored.Revision != update.Revision {
		t.Fatalf("update was not rolled back: %+v, %v", stored, err)
	}
}

func canonicalTestFolder(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeLoopFile(t *testing.T, base, name, body string) string {
	t.Helper()
	root := filepath.Join(base, ".agents", "loops")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

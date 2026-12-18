package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/app"
	appscheduler "github.com/igorzygin/go-chamber/internal/app/scheduler"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type watchedTaskRepo struct {
	appscheduler.ScheduledTaskRepo
	firstList sync.Once
	ready     chan struct{}
}

func (r *watchedTaskRepo) ListScheduledTasks(ctx context.Context) ([]app.ScheduledTask, error) {
	tasks, err := r.ScheduledTaskRepo.ListScheduledTasks(ctx)
	r.firstList.Do(func() { close(r.ready) })
	return tasks, err
}

func TestScheduledTaskWatchWakesForNewDeadlinesWithoutWaitingForPoll(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	repo := &watchedTaskRepo{ScheduledTaskRepo: openTest(t).ScheduledTasks(), ready: make(chan struct{})}
	launched := make(chan time.Time, 1)
	scheduler := appscheduler.NewScheduledTasks(repo, func(_ context.Context, task app.ScheduledTask) (domain.SessionID, error) {
		launched <- task.NextAt
		return "started-session", nil
	}, nil, time.Now)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		scheduler.Watch(ctx, time.Hour, func(err error) { t.Error(err) })
	}()
	t.Cleanup(func() { cancel(); <-stopped })
	select {
	case <-repo.ready:
	case <-time.After(3 * time.Second):
		t.Fatal("scheduler did not start")
	}
	due := time.Now().Add(250 * time.Millisecond)
	_, err := scheduler.Save(ctx, "", app.ScheduledTaskInput{Name: "Deadline", Prompt: "Write an update", Enabled: true, Schedule: domain.TaskSchedule{Kind: "once", At: due}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-launched:
		if !got.Equal(due) || time.Now().Before(due) {
			t.Fatalf("scheduled occurrence = %s at %s, want %s", got, time.Now(), due)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("scheduler slept past the new deadline")
	}
}

func TestScheduledTaskDispatchDoesNotRepeatAfterRestart(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "schedule.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var launched []string
	launcher := func(_ context.Context, task app.ScheduledTask) (domain.SessionID, error) {
		launched = append(launched, task.Prompt)
		return "started-session", nil
	}
	scheduler := appscheduler.NewScheduledTasks(store.ScheduledTasks(), launcher, nil, func() time.Time { return now })
	task, err := scheduler.Save(ctx, "", app.ScheduledTaskInput{Name: "Morning update", Prompt: "Write an update", Enabled: true, Schedule: domain.TaskSchedule{Kind: "once", At: now.Add(time.Minute)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := scheduler.Tick(ctx); err != nil || len(launched) != 0 {
		t.Fatalf("early tick launched %v, %v", launched, err)
	}
	now = now.Add(time.Minute)
	if err := scheduler.Tick(ctx); err != nil || len(launched) != 1 {
		t.Fatalf("due tick launched %v, %v", launched, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	scheduler = appscheduler.NewScheduledTasks(store.ScheduledTasks(), launcher, nil, func() time.Time { return now })
	if err := scheduler.Tick(ctx); err != nil || len(launched) != 1 {
		t.Fatalf("restart launched %v, %v", launched, err)
	}
	runs, err := scheduler.Runs(ctx, task.ID)
	if err != nil || len(runs) != 1 || runs[0].SessionID != "started-session" || !runs[0].ScheduledFor.Equal(now) {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
}

func TestAbandonedScheduledDispatchRemainsInHistoryWithoutRedelivery(t *testing.T) {
	ctx := t.Context()
	store := openTest(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	repo := store.ScheduledTasks()
	scheduler := appscheduler.NewScheduledTasks(repo, func(context.Context, app.ScheduledTask) (domain.SessionID, error) {
		t.Fatal("an already claimed occurrence was launched again")
		return "", nil
	}, nil, func() time.Time { return now })
	task, err := scheduler.Save(ctx, "", app.ScheduledTaskInput{Name: "Daily", Prompt: "Summarize", Enabled: true, Schedule: domain.TaskSchedule{Kind: "daily", Timezone: "UTC", Times: []string{"10:05"}}})
	if err != nil {
		t.Fatal(err)
	}
	now = task.NextAt
	next, err := task.Schedule.Next(now)
	if err != nil {
		t.Fatal(err)
	}
	run := app.ScheduledRun{ID: "claimed", TaskID: task.ID, ScheduledFor: now, StartedAt: now, Status: "dispatching"}
	if claimed, err := repo.ClaimScheduledRun(ctx, task, &run, next); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	run.ID = "duplicate"
	if claimed, err := repo.ClaimScheduledRun(ctx, task, &run, next); err != nil || claimed {
		t.Fatalf("stale claim = %v, %v", claimed, err)
	}
	if err := scheduler.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := scheduler.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	runs, err := scheduler.Runs(ctx, task.ID)
	if err != nil || len(runs) != 1 || runs[0].Status != "interrupted" {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
}

func TestScheduledTargetClaimsQueueAndRunTogether(t *testing.T) {
	ctx := t.Context()
	store := openTest(t)
	target := domain.SessionSnapshot{ID: "target", Agent: domain.AgentNative, Cwd: "/repo"}
	if err := store.Sessions().Save(ctx, target); err != nil {
		t.Fatal(err)
	}
	repo, queue := store.ScheduledTasks(), store.MessageQueue()
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	task := app.ScheduledTask{ID: "task", NextAt: now, ScheduledTaskInput: app.ScheduledTaskInput{
		Name: "Report", Prompt: "Prepare report", Enabled: true, TargetSessionID: target.ID, Cwd: target.Cwd,
		Model: "openrouter:test/reviewer", Effort: "high",
	}}
	if err := repo.SaveScheduledTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	task.Revision = 1
	first := app.ScheduledRun{ID: "queued", TaskID: task.ID, SessionID: target.ID, Status: "queued", StartedAt: now, ScheduledFor: now}
	if claimed, err := repo.ClaimScheduledRun(ctx, task, &first, now.Add(time.Minute)); err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	nextTask, err := repo.GetScheduledTask(ctx, task.ID)
	if err != nil || !nextTask.NextAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("next task = %+v, %v", nextTask, err)
	}
	second := app.ScheduledRun{ID: "repeat", TaskID: task.ID, SessionID: target.ID, Status: "queued", StartedAt: nextTask.NextAt, ScheduledFor: nextTask.NextAt}
	if claimed, err := repo.ClaimScheduledRun(ctx, nextTask, &second, now.Add(2*time.Minute)); err != nil || !claimed || second.Status != "skipped" {
		t.Fatalf("repeat = %v, %+v, %v", claimed, second, err)
	}
	messages, err := queue.ListQueuedMessages(ctx, target.ID)
	if err != nil || len(messages) != 1 || messages[0].ID != first.ID || !messages[0].Scheduled || messages[0].Text != task.Prompt {
		t.Fatalf("queue = %+v, %v", messages, err)
	}
	if messages[0].Model != task.Model || messages[0].Effort != task.Effort {
		t.Fatalf("queue model = %q / %q, want %q / %q", messages[0].Model, messages[0].Effort, task.Model, task.Effort)
	}
	message, err := queue.ClaimQueuedMessage(ctx, target.ID)
	if err != nil || message == nil {
		t.Fatalf("message = %+v, %v", message, err)
	}
	if err := queue.FinishQueuedMessage(ctx, target.ID, message.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	runs, err := repo.ListScheduledRuns(ctx, task.ID)
	if err != nil || len(runs) != 2 || runs[0].Status != "skipped" || runs[1].Status != "started" {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	current, err := repo.GetScheduledTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	duplicate := app.ScheduledRun{ID: first.ID, TaskID: task.ID, SessionID: target.ID, Status: "queued", StartedAt: current.NextAt, ScheduledFor: current.NextAt}
	if claimed, err := repo.ClaimScheduledRun(ctx, current, &duplicate, current.NextAt.Add(time.Minute)); err == nil || claimed {
		t.Fatalf("duplicate run = %v, %v", claimed, err)
	}
	persisted, err := repo.GetScheduledTask(ctx, task.ID)
	if err != nil || persisted.Revision != current.Revision || !persisted.NextAt.Equal(current.NextAt) {
		t.Fatalf("rollback changed the deadline = %+v, %v", persisted, err)
	}
	messages, err = queue.ListQueuedMessages(ctx, target.ID)
	if err != nil || len(messages) != 0 {
		t.Fatalf("queue retained a rolled-back run: %+v, %v", messages, err)
	}

	pending := app.ScheduledRun{ID: "interrupted", TaskID: task.ID, SessionID: target.ID, Status: "queued", StartedAt: current.NextAt, ScheduledFor: current.NextAt}
	if claimed, err := repo.ClaimScheduledRun(ctx, current, &pending, current.NextAt.Add(time.Minute)); err != nil || !claimed {
		t.Fatalf("new claim = %v, %v", claimed, err)
	}
	message, err = queue.ClaimQueuedMessage(ctx, target.ID)
	if err != nil || message == nil || message.ID != pending.ID {
		t.Fatalf("message before restart = %+v, %v", message, err)
	}
	if err := queue.RecoverQueuedMessages(ctx); err != nil {
		t.Fatal(err)
	}
	runs, err = repo.ListScheduledRuns(ctx, task.ID)
	if err != nil || len(runs) != 3 || runs[0].Status != "interrupted" {
		t.Fatalf("runs after restart = %+v, %v", runs, err)
	}
	messages, err = queue.ListQueuedMessages(ctx, target.ID)
	if err != nil || len(messages) != 0 {
		t.Fatalf("the interrupted run is still in the queue: %+v, %v", messages, err)
	}

	current, err = repo.GetScheduledTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	cancelled := app.ScheduledRun{ID: "cancelled", TaskID: task.ID, SessionID: target.ID, Status: "queued", StartedAt: now}
	if claimed, err := repo.ClaimScheduledRun(ctx, current, &cancelled, current.NextAt); err != nil || !claimed {
		t.Fatalf("manual claim = %v, %v", claimed, err)
	}
	if err := repo.DeleteScheduledTask(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	messages, err = queue.ListQueuedMessages(ctx, target.ID)
	if err != nil || len(messages) != 0 {
		t.Fatalf("deleted task is still in the queue: %+v, %v", messages, err)
	}
}

func TestCronScheduledTaskDispatchesAndPersistsTheNextOccurrence(t *testing.T) {
	ctx := t.Context()
	repo := openTest(t).ScheduledTasks()
	now := time.Date(2026, 12, 4, 7, 59, 0, 0, time.UTC)
	schedule := domain.TaskSchedule{Kind: "cron", Cron: "17 0 9 * * MON-FRI", Timezone: "Europe/Paris"}
	var launches int
	scheduler := appscheduler.NewScheduledTasks(repo, func(context.Context, app.ScheduledTask) (domain.SessionID, error) {
		launches++
		return "cron-session", nil
	}, nil, func() time.Time { return now })
	task, err := scheduler.Save(ctx, "", app.ScheduledTaskInput{Name: "Weekday report", Prompt: "Write a report", Enabled: true, Schedule: schedule})
	if err != nil {
		t.Fatal(err)
	}
	friday := now.Add(time.Minute + 17*time.Second)
	if !task.NextAt.Equal(friday) {
		t.Fatalf("next occurrence = %s, want %s", task.NextAt, friday)
	}
	if err := scheduler.Tick(ctx); err != nil || launches != 0 {
		t.Fatalf("early tick launched %d times, %v", launches, err)
	}
	now = friday
	if err := scheduler.Tick(ctx); err != nil || launches != 1 {
		t.Fatalf("due tick launched %d times, %v", launches, err)
	}
	persisted, err := repo.GetScheduledTask(ctx, task.ID)
	monday := friday.AddDate(0, 0, 3)
	if err != nil || !persisted.NextAt.Equal(monday) || persisted.Schedule.Cron != schedule.Cron || persisted.Schedule.Timezone != schedule.Timezone {
		t.Fatalf("persisted schedule = %+v, %v, want next occurrence %s", persisted, err, monday)
	}
}

func TestScheduledTaskEditsKeepTheLastValidSchedule(t *testing.T) {
	ctx := t.Context()
	repo := openTest(t).ScheduledTasks()
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	service := appscheduler.NewScheduledTasks(repo, nil, nil, func() time.Time { return now })
	input := app.ScheduledTaskInput{
		Name: "Report", Prompt: "Review the latest report", Enabled: true,
		Schedule: domain.TaskSchedule{Kind: "once", At: now.Add(time.Hour)},
	}
	original, err := service.Save(ctx, "", input)
	if err != nil {
		t.Fatal(err)
	}
	edit := input
	edit.Schedule.At = now.Add(2 * time.Hour)
	updated, err := service.Save(ctx, original.ID, edit)
	if err != nil || updated.Revision != original.Revision+1 || !updated.NextAt.Equal(edit.Schedule.At) {
		t.Fatalf("updated task = %+v, %v", updated, err)
	}
	for _, tc := range []struct {
		name   string
		change func(*app.ScheduledTaskInput)
		want   error
	}{
		{"base without worktree", func(in *app.ScheduledTaskInput) { in.BaseBranch = "main" }, app.ErrInvalidScheduledTask},
		{"unknown agent", func(in *app.ScheduledTaskInput) { in.Agent = "unknown" }, app.ErrInvalidScheduledTask},
		{"invalid model", func(in *app.ScheduledTaskInput) { in.Model = "invalid model" }, domain.ErrInvalidModel},
		{"goal with negative budget", func(in *app.ScheduledTaskInput) { in.Goal, in.TokenBudget = true, -1 }, app.ErrInvalidScheduledTask},
		{"goal with oversized objective", func(in *app.ScheduledTaskInput) {
			in.Goal, in.Prompt = true, strings.Repeat("a", domain.GoalObjectiveLimit+1)
		}, app.ErrInvalidScheduledTask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := edit
			tc.change(&invalid)
			if _, err := service.Save(ctx, original.ID, invalid); !errors.Is(err, tc.want) {
				t.Fatalf("invalid change = %v, want %v", err, tc.want)
			}
		})
	}
	if _, err := service.Save(ctx, "missing", edit); !errors.Is(err, app.ErrScheduledTaskMissing) {
		t.Fatalf("update missing task = %v", err)
	}
	if err := service.Delete(ctx, "missing"); !errors.Is(err, app.ErrScheduledTaskMissing) {
		t.Fatalf("delete missing task = %v", err)
	}
	stored, err := repo.GetScheduledTask(ctx, original.ID)
	if err != nil || stored.Revision != updated.Revision || !stored.NextAt.Equal(updated.NextAt) {
		t.Fatalf("invalid edits changed schedule: %+v, %v", stored, err)
	}
}

func TestScheduledTaskNeverQueuesWorkInAMovedSession(t *testing.T) {
	ctx := t.Context()
	store := openTest(t)
	target, err := domain.NewSession("moved", domain.AgentNative, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Sessions().Save(ctx, target.Snapshot()); err != nil {
		t.Fatal(err)
	}
	manager := app.NewManager(app.ManagerConfig{Repo: store.Sessions(), Bus: hub.New()})
	t.Cleanup(manager.Close)
	queue := app.NewMessageQueue(ctx, manager, store.MessageQueue())
	now := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	repo := store.ScheduledTasks()
	service := appscheduler.NewScheduledTasks(repo, nil, nil, func() time.Time { return now }).WithMessageQueue(queue)
	task := app.ScheduledTask{ID: "pinned-prompt", ScheduledTaskInput: app.ScheduledTaskInput{
		Name: "Report", Prompt: "Review files from this project", Cwd: t.TempDir(), TargetSessionID: target.ID(),
		Schedule: domain.TaskSchedule{Kind: "once", At: now.Add(time.Hour)},
	}}
	if err := repo.SaveScheduledTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	run, err := service.RunNow(ctx, task.ID, "")
	if err != nil || run.Status != "failed" || !run.ExistingSession || !strings.Contains(run.Error, "the target session moved") {
		t.Fatalf("run for a moved target = %+v, %v", run, err)
	}
	if runs, err := service.Runs(ctx, task.ID); err != nil || len(runs) != 1 || runs[0].ID != run.ID || runs[0].Status != run.Status {
		t.Fatalf("stored runs = %+v, %v", runs, err)
	}
	if messages, err := queue.List(ctx, target.ID()); err != nil || len(messages) != 0 {
		t.Fatalf("the wrong project received a message: %+v, %v", messages, err)
	}
	if err := service.Delete(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	withoutQueue := appscheduler.NewScheduledTasks(repo, nil, nil, func() time.Time { return now })
	if _, err := withoutQueue.Save(ctx, "", task.ScheduledTaskInput); !errors.Is(err, app.ErrInvalidScheduledTask) {
		t.Fatalf("target schedule accepted without a queue: %v", err)
	}
}

func TestHashedCronPreviewMatchesTheSavedScheduleAndItsNextRun(t *testing.T) {
	ctx := t.Context()
	repo := openTest(t).ScheduledTasks()
	now := time.Date(2026, 12, 3, 8, 59, 0, 0, time.UTC)
	scheduler := appscheduler.NewScheduledTasks(repo, func(context.Context, app.ScheduledTask) (domain.SessionID, error) {
		return "hash-session", nil
	}, nil, func() time.Time { return now })
	schedule := domain.TaskSchedule{Kind: "cron", Cron: "H 0 9 * * *", Timezone: "UTC"}
	input := app.ScheduledTaskInput{Name: "Hashed report", Prompt: "Write a report", Enabled: true, Schedule: schedule}
	preview, err := scheduler.PreviewCron(input.Name, input.Cwd, schedule.Cron, schedule.Timezone)
	if err != nil || len(preview) != 4 {
		t.Fatalf("preview = %v, %v", preview, err)
	}
	saved, err := scheduler.Save(ctx, "", input)
	if err != nil || !saved.NextAt.Equal(preview[0]) {
		t.Fatalf("saved schedule = %+v, %v, want %s", saved, err, preview[0])
	}
	now = saved.NextAt
	if err := scheduler.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	saved, err = repo.GetScheduledTask(ctx, saved.ID)
	if err != nil || !saved.NextAt.Equal(preview[1]) {
		t.Fatalf("next saved occurrence = %+v, %v, want %s", saved, err, preview[1])
	}
}

func TestScheduledCronRestoreMigratesLegacyDeadlinesOnce(t *testing.T) {
	ctx := t.Context()
	repo := openTest(t).ScheduledTasks()
	now := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	scheduler := appscheduler.NewScheduledTasks(repo, nil, nil, func() time.Time { return now })
	input := app.ScheduledTaskInput{Name: "Shift report", Prompt: "Write a report", Enabled: true,
		Schedule: domain.TaskSchedule{Kind: "cron", Cron: "30 2 * * *", Timezone: "America/New_York"}}
	stale := app.ScheduledTask{ScheduledTaskInput: input, ID: "legacy-gap", NextAt: time.Date(2026, 3, 9, 6, 30, 0, 0, time.UTC)}
	overdue := app.ScheduledTask{ScheduledTaskInput: input, ID: "overdue", NextAt: now.Add(-time.Hour)}
	for _, task := range []app.ScheduledTask{stale, overdue} {
		if err := repo.SaveScheduledTask(ctx, task); err != nil {
			t.Fatal(err)
		}
	}
	if err := scheduler.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC)
	found, err := repo.GetScheduledTask(ctx, stale.ID)
	if err != nil || !found.NextAt.Equal(want) {
		t.Fatalf("restored gap = %s, %v, want %s", found.NextAt, err, want)
	}
	found, err = repo.GetScheduledTask(ctx, overdue.ID)
	if err != nil || !found.NextAt.Equal(overdue.NextAt) {
		t.Fatalf("restored overdue = %s, %v, want %s", found.NextAt, err, overdue.NextAt)
	}
	saved, err := scheduler.Save(ctx, "", input)
	if err != nil || !saved.NextAt.Equal(want) {
		t.Fatalf("saved deadline = %s, %v, want %s", saved.NextAt, err, want)
	}
	now = time.Date(2026, 3, 8, 7, 15, 0, 0, time.UTC)
	if err := scheduler.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{saved.ID, stale.ID} {
		found, err := repo.GetScheduledTask(ctx, id)
		if err != nil || !found.NextAt.Equal(want) {
			t.Fatalf("restart during landing hour lost %v: %s, %v, want %s", id, found.NextAt, err, want)
		}
	}
}

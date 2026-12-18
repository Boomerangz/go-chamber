package scheduler

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeHistory map[domain.SessionID][]domain.Event

func (h fakeHistory) Requests(_ domain.SessionID) []domain.Event { return nil }

func (h fakeHistory) History(id domain.SessionID, since domain.Seq) []domain.Event {
	var out []domain.Event
	for _, ev := range h[id] {
		if ev.Seq > since {
			out = append(out, ev)
		}
	}
	return out
}

type scheduledCleanupRepoStub struct {
	ScheduledTaskRepo
	jobs     []app.ScheduledWorktreeCleanup
	saved    []app.ScheduledWorktreeCleanup
	writeErr error
}

func (r *scheduledCleanupRepoStub) PendingScheduledWorktreeCleanups(context.Context) ([]app.ScheduledWorktreeCleanup, error) {
	return r.jobs, nil
}

func (r *scheduledCleanupRepoStub) SaveScheduledWorktreeCleanup(_ context.Context, job app.ScheduledWorktreeCleanup) error {
	if r.writeErr != nil {
		return r.writeErr
	}
	r.saved = append(r.saved, job)
	return nil
}

type scheduledCleanupDriverStub struct {
	ScheduledWorktreeCleanupDriver
	calls int
	err   error
}

func (d *scheduledCleanupDriverStub) CleanScheduledWorktree(context.Context, app.ScheduledWorktreeCleanup) (string, string, error) {
	d.calls++
	return "removed", "", d.err
}

func TestScheduledCleanupKeepsWorktreesUntilOutcomeIsKnownOrAfterUserReuse(t *testing.T) {
	for _, tc := range []struct {
		name      string
		runStatus string
		events    []domain.Event
		reason    string
	}{
		{name: "dispatch in progress", runStatus: "dispatching"},
		{name: "turn still active", runStatus: "started", events: []domain.Event{
			{Seq: 1, Type: domain.EventItemUpdated, Item: &domain.Item{Kind: domain.ItemUserMessage, Origin: domain.OriginScheduled}},
		}},
		{name: "scheduling data removed", reason: "The schedule was deleted before the run outcome was recorded"},
		{name: "user sent a new message", runStatus: "started", reason: "The session was reused after this run", events: []domain.Event{
			{Seq: 1, Type: domain.EventTurnEnded, Result: &domain.TurnResult{}},
			{Seq: 2, Type: domain.EventItemUpdated, Item: &domain.Item{Kind: domain.ItemUserMessage}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := app.ScheduledWorktreeCleanup{RunID: "run", SessionID: "scheduled", Status: "waiting", RunStatus: tc.runStatus}
			repo := &scheduledCleanupRepoStub{jobs: []app.ScheduledWorktreeCleanup{job}}
			driver := &scheduledCleanupDriverStub{}
			service := NewScheduledTasks(repo, nil, fakeHistory{job.SessionID: tc.events}, time.Now).WithWorktreeCleanup(driver)
			if err := service.processScheduledWorktreeCleanups(t.Context()); err != nil {
				t.Fatal(err)
			}
			var want []app.ScheduledWorktreeCleanup
			if tc.reason != "" {
				job.Status, job.Error = "retained", tc.reason
				want = append(want, job)
			}
			if driver.calls != 0 || !slices.Equal(repo.saved, want) {
				t.Fatalf("cleanup calls %d, saved %+v, want %+v", driver.calls, repo.saved, want)
			}
		})
	}
}

func TestScheduledCleanupRecordsIntentBeforeGitAndPersistsFailure(t *testing.T) {
	job := app.ScheduledWorktreeCleanup{RunID: "run", SessionID: "scheduled", Status: "waiting", RunStatus: "failed"}
	storeErr := errors.New("could not save cleanup intent")
	gitErr := errors.New("could not inspect checkout")
	repo := &scheduledCleanupRepoStub{jobs: []app.ScheduledWorktreeCleanup{job}, writeErr: storeErr}
	driver := &scheduledCleanupDriverStub{err: gitErr}
	service := NewScheduledTasks(repo, nil, nil, time.Now).WithWorktreeCleanup(driver)
	if err := service.processScheduledWorktreeCleanups(t.Context()); !errors.Is(err, storeErr) || driver.calls != 0 {
		t.Fatalf("Git was touched despite a failed intent write: %d calls, %v", driver.calls, err)
	}
	repo.writeErr = nil
	if err := service.processScheduledWorktreeCleanups(t.Context()); err != nil {
		t.Fatal(err)
	}
	if driver.calls != 1 || len(repo.saved) != 2 || repo.saved[0].Status != "removing" ||
		repo.saved[1].Status != "failed" || repo.saved[1].Error != gitErr.Error() {
		t.Fatalf("cleanup calls %d, saved %+v", driver.calls, repo.saved)
	}
}

type scheduledRunRepoStub struct {
	ScheduledTaskRepo
	runs   []app.ScheduledRun
	saved  []app.ScheduledRun
	result error
}

func (r *scheduledRunRepoStub) ListScheduledRuns(context.Context, string) ([]app.ScheduledRun, error) {
	return slices.Clone(r.runs), nil
}

func (r *scheduledRunRepoStub) SaveScheduledRunResult(_ context.Context, run app.ScheduledRun) error {
	if r.result != nil {
		return r.result
	}
	r.saved = append(r.saved, run)
	return nil
}

func TestScheduledRunRecordsTheOutcomeAfterItsOwnPrompt(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result domain.TurnResult
		detail string
	}{
		{"failed", domain.TurnResult{IsError: true, Error: "provider unavailable"}, "provider unavailable"},
		{"interrupted", domain.TurnResult{InterruptionReason: domain.ExitServerRestart}, string(domain.ExitServerRestart)},
		{string(domain.GoalBudgetLimited), domain.TurnResult{
			Goal: &domain.GoalTurnResult{Status: domain.GoalBudgetLimited, Note: "budget used"},
		}, "budget used"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id domain.SessionID = "session"
			run := app.ScheduledRun{ID: "run", SessionID: id, Status: "started", ExistingSession: true}
			repo := &scheduledRunRepoStub{runs: []app.ScheduledRun{run}, result: errors.New("storage unavailable")}
			history := fakeHistory{id: []domain.Event{
				{Seq: 1, Type: domain.EventTurnEnded, Result: &domain.TurnResult{}},
				{Seq: 2, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "run", Kind: domain.ItemUserMessage, Origin: domain.OriginScheduled}},
				{Seq: 3, Type: domain.EventTurnEnded, Result: &tc.result},
			}}
			service := NewScheduledTasks(repo, nil, history, time.Now)
			if runs, err := service.Runs(t.Context(), "task"); !errors.Is(err, repo.result) || runs != nil {
				t.Fatalf("run result with failed save = %+v, %v", runs, err)
			}
			repo.result = nil
			runs, err := service.Runs(t.Context(), "task")
			if err != nil || len(runs) != 1 || runs[0].Status != tc.name || runs[0].Error != tc.detail || !slices.Equal(runs, repo.saved) {
				t.Fatalf("results = %+v, stored %+v, %v", runs, repo.saved, err)
			}
		})
	}
}

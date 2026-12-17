package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrInvalidScheduledTask = errors.New("invalid scheduled task")
	ErrScheduledTaskMissing = errors.New("scheduled task not found")
	ErrScheduledTaskChanged = errors.New("scheduled task changed; reload and try again")
)

const cronScheduleVersion = 1

type ScheduledTaskInput struct {
	Name            string              `json:"name"`
	Prompt          string              `json:"prompt"`
	Cwd             string              `json:"cwd"` // An empty directory starts a standalone chat.
	Agent           domain.AgentKind    `json:"agent"`
	Model           string              `json:"model"`
	Effort          string              `json:"effort"`
	Enabled         bool                `json:"enabled"`
	Goal            bool                `json:"goal"`
	TokenBudget     int64               `json:"tokenBudget"`
	TargetSessionID domain.SessionID    `json:"targetSessionId,omitempty"`
	RunInWorktree   bool                `json:"runInWorktree,omitempty"`
	BaseBranch      string              `json:"baseBranch,omitempty"`
	CleanupWorktree bool                `json:"cleanupWorktree,omitempty"`
	Schedule        domain.TaskSchedule `json:"schedule"`
}

type ScheduledTask struct {
	ScheduledTaskInput
	ID              string         `json:"id"`
	Revision        int64          `json:"revision"`
	NextAt          time.Time      `json:"nextAt,omitzero"`
	PermissionMode  string         `json:"permissionMode,omitempty"`
	Loop            *ScheduledLoop `json:"loop,omitempty"`
	ScheduleVersion int            `json:"-"`
}

type ScheduledRun struct {
	ID              string           `json:"id"`
	TaskID          string           `json:"taskId"`
	SessionID       domain.SessionID `json:"sessionId,omitempty"`
	ScheduledFor    time.Time        `json:"scheduledFor,omitzero"`
	StartedAt       time.Time        `json:"startedAt"`
	Status          string           `json:"status"`
	Error           string           `json:"error,omitempty"`
	ExistingSession bool             `json:"existingSession,omitempty"`
	CleanupStatus   string           `json:"cleanupStatus,omitempty"`
	CleanupError    string           `json:"cleanupError,omitempty"`
}

type ScheduledTaskRepo interface {
	ListScheduledTasks(context.Context) ([]ScheduledTask, error)
	GetScheduledTask(context.Context, string) (ScheduledTask, error)
	SaveScheduledTask(context.Context, ScheduledTask) error
	DeleteScheduledTask(context.Context, string) error
	ApplyLoopChanges(ctx context.Context, saves, removals []ScheduledTask) error
	ClaimScheduledRun(context.Context, ScheduledTask, *ScheduledRun, time.Time) (bool, error)
	SaveScheduledRunResult(context.Context, ScheduledRun) error
	ListScheduledRuns(context.Context, string) ([]ScheduledRun, error)
	InterruptScheduledDispatches(context.Context) error
	SaveScheduledWorktreeCleanup(context.Context, ScheduledWorktreeCleanup) error
	PendingScheduledWorktreeCleanups(context.Context) ([]ScheduledWorktreeCleanup, error)
}

type ScheduledTasks struct {
	repo      ScheduledTaskRepo
	launch    func(context.Context, ScheduledTask) (domain.SessionID, error)
	history   EventHistory
	now       func() time.Time
	loops     LoopFiles
	loopMu    sync.Mutex
	wake      chan struct{}
	queue     *MessageQueue
	cleanup   ScheduledWorktreeCleanupDriver
	cleanupMu sync.Mutex
	opMu      sync.Mutex
}

func (s *ScheduledTasks) WithMessageQueue(queue *MessageQueue) *ScheduledTasks {
	s.queue = queue
	return s
}

func NewScheduledTasks(repo ScheduledTaskRepo, launch func(context.Context, ScheduledTask) (domain.SessionID, error), history EventHistory, now func() time.Time) *ScheduledTasks {
	return &ScheduledTasks{repo: repo, launch: launch, history: history, now: now, wake: make(chan struct{}, 1)}
}

func (s *ScheduledTasks) Restore(ctx context.Context) error {
	if err := s.repo.InterruptScheduledDispatches(ctx); err != nil {
		return err
	}
	tasks, err := s.repo.ListScheduledTasks(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, task := range tasks {
		if task.Schedule.Kind != "cron" || task.ScheduleVersion >= cronScheduleVersion {
			continue
		}
		if task.Enabled && task.NextAt.After(now) {
			next, err := task.nextOccurrence(now)
			if err != nil {
				continue
			}
			task.NextAt = next
		}
		task.ScheduleVersion = cronScheduleVersion
		if err := s.repo.SaveScheduledTask(ctx, task); err != nil && !errors.Is(err, ErrScheduledTaskChanged) {
			return err
		}
	}
	return nil
}

func (s *ScheduledTasks) List(ctx context.Context) ([]ScheduledTask, error) {
	tasks, err := s.repo.ListScheduledTasks(ctx)
	return visibleScheduledTasks(tasks), err
}

func (s *ScheduledTasks) Get(ctx context.Context, id string) (ScheduledTask, error) {
	return s.repo.GetScheduledTask(ctx, id)
}

func (s *ScheduledTasks) Save(ctx context.Context, id string, input ScheduledTaskInput) (ScheduledTask, error) {
	return s.SaveExpected(ctx, id, nil, input)
}

func (s *ScheduledTasks) SaveExpected(ctx context.Context, id string, expectedRevision *int64, input ScheduledTaskInput) (ScheduledTask, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	input.Name, input.Prompt = strings.TrimSpace(input.Name), strings.TrimSpace(input.Prompt)
	input.Cwd = strings.TrimSpace(input.Cwd)
	input.BaseBranch = strings.TrimSpace(input.BaseBranch)
	if err := input.validate(); err != nil {
		return ScheduledTask{}, err
	}
	if input.TargetSessionID != "" {
		target, err := s.scheduledTarget(ctx, input.TargetSessionID)
		if err != nil {
			return ScheduledTask{}, err
		}
		if input.Agent != "" && input.Agent != domain.AgentNative {
			return ScheduledTask{}, fmt.Errorf("%w: the target must use Native", ErrInvalidScheduledTask)
		}
		if input.Model == "" && input.Effort != "" {
			return ScheduledTask{}, fmt.Errorf("%w: select a model to override its reasoning effort", domain.ErrInvalidModel)
		}
		if input.Model != "" {
			if _, err := s.queue.sessions.resolveNativeTurnModel(ctx, target.ID, input.Model, input.Effort); err != nil {
				return ScheduledTask{}, err
			}
		}
		if input.Goal && target.ParentID != "" {
			return ScheduledTask{}, fmt.Errorf("%w: a goal needs a root session", ErrInvalidScheduledTask)
		}
		input.Cwd = target.Cwd
	}
	task := ScheduledTask{ID: id, ScheduledTaskInput: input}
	if input.Schedule.Kind == "cron" {
		task.ScheduleVersion = cronScheduleVersion
	}
	next, err := task.nextOccurrence(s.now())
	if err != nil {
		return ScheduledTask{}, err
	}
	if input.Enabled && next.IsZero() {
		return ScheduledTask{}, fmt.Errorf("%w: choose a future date for an enabled one-time task", ErrInvalidScheduledTask)
	}
	if !input.Enabled {
		next = time.Time{}
	}
	task.NextAt = next
	if id == "" {
		task.ID = randomID()
	} else {
		previous, err := s.repo.GetScheduledTask(ctx, id)
		if err != nil {
			return ScheduledTask{}, err
		}
		if previous.Loop != nil {
			return ScheduledTask{}, errLoopSource
		}
		if expectedRevision != nil && previous.Revision != *expectedRevision {
			return ScheduledTask{}, ErrScheduledTaskChanged
		}
		task.Revision = previous.Revision
	}
	if err := s.repo.SaveScheduledTask(ctx, task); err != nil {
		return ScheduledTask{}, err
	}
	task.Revision++
	s.notifyScheduleChange()
	return task, nil
}

func (task ScheduledTask) nextOccurrence(after time.Time) (time.Time, error) {
	key := task.Name
	if task.Loop != nil {
		key = task.Loop.Path
	}
	return task.Schedule.NextSeeded(after, task.Cwd+"\x00"+key)
}

func (s *ScheduledTasks) PreviewCron(name, cwd, expression, timezone string) ([]time.Time, error) {
	task := ScheduledTask{ScheduledTaskInput: ScheduledTaskInput{
		Name: strings.TrimSpace(name), Cwd: strings.TrimSpace(cwd),
		Schedule: domain.TaskSchedule{Kind: "cron", Cron: expression, Timezone: strings.TrimSpace(timezone)},
	}}
	results := make([]time.Time, 0, 4)
	after := s.now()
	for range cap(results) {
		next, err := task.nextOccurrence(after)
		if err != nil {
			return nil, err
		}
		results = append(results, next)
		after = next
	}
	return results, nil
}

func (s *ScheduledTasks) notifyScheduleChange() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (in ScheduledTaskInput) validate() error {
	if in.Name == "" || len([]rune(in.Name)) > 80 || in.Prompt == "" {
		return fmt.Errorf("%w: enter a name of up to 80 characters and a prompt", ErrInvalidScheduledTask)
	}
	if in.Cwd != "" && !filepath.IsAbs(in.Cwd) {
		return fmt.Errorf("%w: project folder must be an absolute path", ErrInvalidScheduledTask)
	}
	if in.RunInWorktree && (in.TargetSessionID != "" || in.Cwd == "") {
		return fmt.Errorf("%w: a new worktree needs a project folder and a new session", ErrInvalidScheduledTask)
	}
	if in.BaseBranch != "" && !in.RunInWorktree {
		return fmt.Errorf("%w: a base branch requires a worktree", ErrInvalidScheduledTask)
	}
	if in.CleanupWorktree && !in.RunInWorktree {
		return fmt.Errorf("%w: automatic cleanup requires a new worktree", ErrInvalidScheduledTask)
	}
	if in.Agent != "" && !in.Agent.Valid() {
		return fmt.Errorf("%w: unknown agent", ErrInvalidScheduledTask)
	}
	if err := domain.ValidateModelChoice(in.Agent, in.Model, in.Effort); err != nil {
		return err
	}
	if in.Goal {
		if in.TokenBudget < 0 || (in.Agent != "" && in.Agent != domain.AgentNative) {
			return fmt.Errorf("%w: a goal requires Native and a nonnegative budget", ErrInvalidScheduledTask)
		}
		if _, err := domain.NewGoal(in.Prompt); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidScheduledTask, err)
		}
	}
	return nil
}

func (s *ScheduledTasks) Delete(ctx context.Context, id string) error {
	return s.DeleteExpected(ctx, id, nil)
}

func (s *ScheduledTasks) DeleteExpected(ctx context.Context, id string, expectedRevision *int64) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	task, err := s.repo.GetScheduledTask(ctx, id)
	if err != nil {
		return err
	}
	if task.Loop != nil {
		return errLoopSource
	}
	if expectedRevision != nil && task.Revision != *expectedRevision {
		return ErrScheduledTaskChanged
	}
	if err := s.repo.DeleteScheduledTask(ctx, id); err != nil {
		return err
	}
	if task.TargetSessionID != "" && s.queue != nil {
		s.queue.changed(task.TargetSessionID)
		s.queue.wake(task.TargetSessionID, true)
	}
	s.notifyScheduleChange()
	return nil
}

func (s *ScheduledTasks) RunNow(ctx context.Context, id, loopVersion string) (ScheduledRun, error) {
	task, err := s.repo.GetScheduledTask(ctx, id)
	if err != nil {
		return ScheduledRun{}, err
	}
	if task.Loop != nil {
		if loopVersion == "" || task.Loop.Version != loopVersion {
			return ScheduledRun{}, ErrScheduledTaskChanged
		}
		task, err = s.refreshLoopForManualRun(ctx, task)
		if err != nil {
			return ScheduledRun{}, err
		}
	}
	run := ScheduledRun{ID: randomID(), TaskID: id, StartedAt: s.now().UTC(), Status: "dispatching"}
	return s.dispatch(ctx, task, run, task.NextAt)
}

func (s *ScheduledTasks) Tick(ctx context.Context) error {
	_, err := s.tick(ctx)
	return err
}

func (s *ScheduledTasks) tick(ctx context.Context) (time.Time, error) {
	tasks, err := s.repo.ListScheduledTasks(ctx)
	if err != nil {
		return time.Time{}, err
	}
	tasks, unavailable, err := s.refreshDueLoops(ctx, tasks)
	var earliest time.Time
	for _, task := range tasks {
		if !task.Enabled || task.NextAt.IsZero() || (task.Loop != nil && unavailable[task.Cwd]) {
			continue
		}
		next := task.NextAt
		if now := s.now(); !next.After(now) {
			var dispatchErr error
			next, dispatchErr = s.dispatchDue(ctx, task, now)
			if dispatchErr != nil && !errors.Is(dispatchErr, ErrScheduledTaskChanged) {
				err = errors.Join(err, dispatchErr)
			}
		}
		if !next.IsZero() && (earliest.IsZero() || next.Before(earliest)) {
			earliest = next
		}
	}
	return earliest, errors.Join(err, s.processScheduledWorktreeCleanups(ctx))
}

func (s *ScheduledTasks) dispatchDue(ctx context.Context, task ScheduledTask, now time.Time) (time.Time, error) {
	next, err := task.nextOccurrence(now)
	if err != nil {
		return time.Time{}, err
	}
	run := ScheduledRun{ID: randomID(), TaskID: task.ID, ScheduledFor: task.NextAt, StartedAt: now.UTC(), Status: "dispatching"}
	if _, err := s.dispatch(ctx, task, run, next); err != nil {
		return time.Time{}, err
	}
	return next, nil
}

func (s *ScheduledTasks) dispatch(ctx context.Context, task ScheduledTask, run ScheduledRun, next time.Time) (ScheduledRun, error) {
	if task.CleanupWorktree {
		s.cleanupMu.Lock()
		defer s.cleanupMu.Unlock()
		ctx = context.WithValue(ctx, scheduledWorktreeTrackerKey{}, s.worktreeTracker(run.ID))
	}
	var targetErr error
	if task.TargetSessionID != "" {
		run.SessionID, run.ExistingSession = task.TargetSessionID, true
		target, err := s.scheduledTarget(ctx, task.TargetSessionID)
		targetErr = err
		if err == nil && target.Cwd != task.Cwd {
			targetErr = fmt.Errorf("%w: the target session moved; select it again", ErrInvalidScheduledTask)
		}
		if targetErr != nil {
			run.Status, run.Error = "failed", targetErr.Error()
		} else {
			run.Status = "queued"
		}
	}
	claimed, err := s.repo.ClaimScheduledRun(ctx, task, &run, next)
	if err != nil {
		return ScheduledRun{}, err
	}
	if !claimed {
		return ScheduledRun{}, ErrScheduledTaskChanged
	}
	if run.ExistingSession {
		if run.Status == "queued" {
			s.queue.changed(run.SessionID)
			s.queue.wake(run.SessionID, true)
		}
		return run, nil
	}
	run.SessionID, err = s.launch(ctx, task)
	run.Status = "started"
	if err != nil {
		run.Status, run.Error = "failed", err.Error()
	}
	return run, s.repo.SaveScheduledRunResult(context.WithoutCancel(ctx), run)
}

func (s *ScheduledTasks) scheduledTarget(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	if s.queue == nil {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: existing-session scheduling is unavailable", ErrInvalidScheduledTask)
	}
	return s.queue.scheduledTarget(ctx, id)
}

func (s *ScheduledTasks) Watch(ctx context.Context, interval time.Duration, logError func(error)) {
	timer := time.NewTimer(interval)
	timer.Stop()
	defer timer.Stop()
	for ctx.Err() == nil {
		next, err := s.tick(ctx)
		if err != nil && ctx.Err() == nil && logError != nil {
			logError(err)
		}
		delay := interval
		if !next.IsZero() {
			delay = max(0, min(interval, next.Sub(s.now())))
		}
		timer.Reset(delay)
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (s *ScheduledTasks) Runs(ctx context.Context, id string) ([]ScheduledRun, error) {
	runs, err := s.repo.ListScheduledRuns(ctx, id)
	if err != nil || s.history == nil {
		return runs, err
	}
	for i, run := range runs {
		if run.Status != "started" {
			continue
		}
		matched := !run.ExistingSession
		for _, event := range s.history.History(run.SessionID, 0) {
			if !matched {
				matched = event.Type == domain.EventItemUpdated && event.Item != nil &&
					event.Item.ID == domain.ItemID(run.ID) && event.Item.Origin == domain.OriginScheduled
				continue
			}
			status, message := scheduledOutcome(event)
			if status == "" {
				continue
			}
			run.Status, run.Error = status, message
			if err := s.repo.SaveScheduledRunResult(ctx, run); err != nil {
				return nil, err
			}
			runs[i] = run
			break
		}
	}
	return runs, nil
}

func scheduledOutcome(event domain.Event) (string, string) {
	if event.Type == domain.EventSessionState && event.Session != nil && event.Session.Status == domain.StatusInterrupted {
		return "interrupted", string(event.Session.Interruption.Reason)
	}
	if event.Type != domain.EventTurnEnded || event.Result == nil {
		return "", ""
	}
	result := event.Result
	if result.InterruptionReason != "" {
		return "interrupted", string(result.InterruptionReason)
	}
	if result.Stopped {
		return "stopped", ""
	}
	if result.IsError {
		return "failed", result.Error
	}
	if result.Goal != nil && result.Goal.Status != domain.GoalComplete {
		return string(result.Goal.Status), result.Goal.Note
	}
	return "complete", ""
}

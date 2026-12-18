package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	errScheduledWorktreeShared = errors.New("another session uses this worktree")
)

type ScheduledWorktreeCleanupDriver interface {
	RecordScheduledWorktree(context.Context, domain.Worktree, string) error
	CleanScheduledWorktree(context.Context, app.ScheduledWorktreeCleanup) (status, detail string, err error)
}

type scheduledWorktreeTrackerKey struct{}
type scheduledWorktreeTracker func(context.Context, domain.SessionSnapshot) error

func (s *ScheduledTasks) WithWorktreeCleanup(driver ScheduledWorktreeCleanupDriver) *ScheduledTasks {
	s.cleanup = driver
	return s
}

func (s *ScheduledTasks) worktreeTracker(runID string) scheduledWorktreeTracker {
	return func(ctx context.Context, session domain.SessionSnapshot) error {
		if s.cleanup == nil || session.Worktree == nil {
			return fmt.Errorf("%w: automatic worktree cleanup is unavailable", app.ErrInvalidScheduledTask)
		}
		job := app.ScheduledWorktreeCleanup{RunID: runID, SessionID: session.ID, Worktree: *session.Worktree, Status: "waiting"}
		if err := s.cleanup.RecordScheduledWorktree(ctx, job.Worktree, runID); err != nil {
			return err
		}
		return s.repo.SaveScheduledWorktreeCleanup(ctx, job)
	}
}

func (s *ScheduledTasks) processScheduledWorktreeCleanups(ctx context.Context) error {
	if s.cleanup == nil {
		return nil
	}
	s.cleanupMu.Lock()
	defer s.cleanupMu.Unlock()
	jobs, err := s.repo.PendingScheduledWorktreeCleanups(ctx)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		if ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		err = errors.Join(err, s.processScheduledWorktreeCleanup(ctx, job))
	}
	return err
}

func (s *ScheduledTasks) processScheduledWorktreeCleanup(ctx context.Context, job app.ScheduledWorktreeCleanup) error {
	if job.RunStatus == "dispatching" {
		return nil
	}
	finished, reused := s.scheduledCleanupHistory(job.SessionID)
	if reused {
		job.Status, job.Error = "retained", "The session was reused after this run"
		return s.repo.SaveScheduledWorktreeCleanup(ctx, job)
	}
	if job.Status == "waiting" && !finished {
		switch job.RunStatus {
		case "started":
			return nil
		case "":
			job.Status, job.Error = "retained", "The schedule was deleted before the run outcome was recorded"
			return s.repo.SaveScheduledWorktreeCleanup(ctx, job)
		}
	}
	// Record intent before touching Git so startup can reconcile an absent folder.
	removing := job
	removing.Status = "removing"
	if err := s.repo.SaveScheduledWorktreeCleanup(ctx, removing); err != nil {
		return err
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	status, detail, err := s.cleanup.CleanScheduledWorktree(finishCtx, job)
	if err != nil {
		// A timeout can arrive between removal and saving session metadata.
		if finishCtx.Err() != nil {
			return err
		}
		status, detail = "failed", err.Error()
	}
	removing.Status, removing.Error = status, detail
	return s.repo.SaveScheduledWorktreeCleanup(finishCtx, removing)
}

func (s *ScheduledTasks) scheduledCleanupHistory(id domain.SessionID) (finished, reused bool) {
	if s.history == nil {
		return false, false
	}
	for _, event := range s.history.History(id, 0) {
		if event.Type == domain.EventItemUpdated && event.Item != nil &&
			event.Item.Kind == domain.ItemUserMessage && event.Item.Origin != domain.OriginScheduled {
			return finished, true
		}
		if status, _ := scheduledOutcome(event); status != "" {
			finished = true
		}
	}
	return finished, false
}

// WorktreeCleanupDriver adapts *app.Worktrees to ScheduledWorktreeCleanupDriver.
type WorktreeCleanupDriver struct {
	worktrees *app.Worktrees
}

// NewWorktreeCleanupDriver returns a ScheduledWorktreeCleanupDriver backed by w.
func NewWorktreeCleanupDriver(w *app.Worktrees) *WorktreeCleanupDriver {
	if w == nil {
		return nil
	}
	return &WorktreeCleanupDriver{worktrees: w}
}

type scheduledWorktreeGit interface {
	RecordScheduledWorktree(context.Context, domain.Worktree, string) error
	CheckScheduledWorktree(context.Context, domain.Worktree, string) error
	PruneScheduledWorktreeBranch(context.Context, domain.Worktree) (bool, error)
}

func (d *WorktreeCleanupDriver) RecordScheduledWorktree(ctx context.Context, wt domain.Worktree, runID string) error {
	git, ok := d.worktrees.Git().(scheduledWorktreeGit)
	if !ok || d.worktrees.Folders() == nil {
		return errors.New("automatic worktree cleanup is unavailable")
	}
	if !app.SafeCleanupWorktree(wt.Repo, d.worktrees.Root(), wt.Path, wt) || !strings.HasPrefix(wt.Branch, app.BranchPrefix+"scheduled-") {
		return app.ErrScheduledWorktreeChanged
	}
	return git.RecordScheduledWorktree(ctx, wt, runID)
}

func (d *WorktreeCleanupDriver) CleanScheduledWorktree(ctx context.Context, job app.ScheduledWorktreeCleanup) (string, string, error) {
	git, ok := d.worktrees.Git().(scheduledWorktreeGit)
	if !ok || d.worktrees.Folders() == nil {
		return "", "", errors.New("automatic worktree cleanup is unavailable")
	}
	session, err := d.worktrees.Sessions().GetSession(ctx, job.SessionID)
	if err != nil {
		return scheduledWorktreeResult(err)
	}
	wt := job.Worktree
	original := wt
	original.Removed = session.Worktree != nil && session.Worktree.Removed
	if session.Worktree == nil || *session.Worktree != original ||
		!app.SafeCleanupWorktree(wt.Repo, d.worktrees.Root(), session.Cwd, wt) ||
		!strings.HasPrefix(wt.Branch, app.BranchPrefix+"scheduled-") {
		return scheduledWorktreeResult(app.ErrScheduledWorktreeChanged)
	}
	exists, err := d.worktrees.Folders().FolderExists(wt.Path)
	if err != nil {
		return "", "", err
	}
	switch {
	case !exists && job.Status == "removing":
		if !session.Worktree.Removed {
			_, err = d.worktrees.Sessions().RemoveWorktree(ctx, job.SessionID, func(current domain.Worktree) error {
				exists, err := d.worktrees.Folders().FolderExists(wt.Path)
				if current != wt || exists {
					return app.ErrScheduledWorktreeChanged
				}
				return err
			})
		}
	case !exists || session.Worktree.Removed:
		return scheduledWorktreeResult(app.ErrScheduledWorktreeChanged)
	default:
		_, err = d.worktrees.RemoveWithHook(ctx, job.SessionID, false, func(current domain.Worktree) error {
			if current != wt {
				return app.ErrScheduledWorktreeChanged
			}
			if err := d.scheduledWorktreeIdle(ctx, session.ID, wt.Path); err != nil {
				return err
			}
			return git.CheckScheduledWorktree(ctx, wt, job.RunID)
		})
	}
	if err != nil {
		return scheduledWorktreeResult(err)
	}
	pruned, err := git.PruneScheduledWorktreeBranch(ctx, wt)
	if err != nil {
		return "removed", "Branch cleanup could not be confirmed: " + err.Error(), nil
	}
	if !pruned {
		return "removed", "The branch was retained", nil
	}
	return "removed", "", nil
}

func (d *WorktreeCleanupDriver) scheduledWorktreeIdle(ctx context.Context, id domain.SessionID, path string) error {
	session, err := d.worktrees.Sessions().GetSession(ctx, id)
	if err != nil {
		return err
	}
	if session.Status == domain.StatusRunning || session.BackgroundTasks > 0 || session.Goal.Active() {
		return domain.ErrSessionBusy
	}
	if lister, ok := d.worktrees.Sessions().(interface {
		ListSessions(context.Context) ([]domain.SessionSnapshot, error)
	}); ok {
		sessions, err := lister.ListSessions(ctx)
		if err != nil {
			return err
		}
		for _, other := range sessions {
			if other.ID != id && other.ArchivedAt.IsZero() && (other.Worktree == nil || !other.Worktree.Removed) &&
				app.PathWithin(app.CanonicalWorktreePath(path), app.CanonicalWorktreePath(other.Cwd)) {
				return errScheduledWorktreeShared
			}
		}
	}
	if lister, ok := d.worktrees.Terminals().(interface{ List() []domain.Terminal }); ok {
		for _, terminal := range lister.List() {
			if terminal.Status == domain.TerminalRunning && app.PathWithin(app.CanonicalWorktreePath(path), app.CanonicalWorktreePath(terminal.Cwd)) {
				return domain.ErrSessionBusy
			}
		}
	}
	return nil
}

func scheduledWorktreeResult(err error) (string, string, error) {
	switch {
	case errors.Is(err, domain.ErrSessionBusy), errors.Is(err, domain.ErrWorktreeRemoving):
		return "waiting", "", nil
	case errors.Is(err, app.ErrWorktreeDirty), errors.Is(err, app.ErrScheduledWorktreeChanged),
		errors.Is(err, errScheduledWorktreeShared), errors.Is(err, app.ErrSessionNotFound):
		return "retained", err.Error(), nil
	default:
		return "", "", err
	}
}

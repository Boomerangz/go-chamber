package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrScheduledWorktreeChanged = errors.New("the worktree no longer belongs to this run")
	errScheduledWorktreeShared  = errors.New("another session uses this worktree")
)

type ScheduledWorktreeCleanup struct {
	RunID     string
	SessionID domain.SessionID
	Worktree  domain.Worktree
	Status    string
	Error     string
	RunStatus string
}

type ScheduledWorktreeCleanupDriver interface {
	RecordScheduledWorktree(context.Context, domain.Worktree, string) error
	CleanScheduledWorktree(context.Context, ScheduledWorktreeCleanup) (status, detail string, err error)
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
			return fmt.Errorf("%w: automatic worktree cleanup is unavailable", ErrInvalidScheduledTask)
		}
		job := ScheduledWorktreeCleanup{RunID: runID, SessionID: session.ID, Worktree: *session.Worktree, Status: "waiting"}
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

func (s *ScheduledTasks) processScheduledWorktreeCleanup(ctx context.Context, job ScheduledWorktreeCleanup) error {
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

type scheduledWorktreeGit interface {
	RecordScheduledWorktree(context.Context, domain.Worktree, string) error
	CheckScheduledWorktree(context.Context, domain.Worktree, string) error
	PruneScheduledWorktreeBranch(context.Context, domain.Worktree) (bool, error)
}

func (w *Worktrees) RecordScheduledWorktree(ctx context.Context, wt domain.Worktree, runID string) error {
	git, ok := w.cfg.Git.(scheduledWorktreeGit)
	if !ok || w.cfg.Folders == nil {
		return errors.New("automatic worktree cleanup is unavailable")
	}
	if !safeCleanupWorktree(wt.Repo, w.cfg.Root, wt.Path, wt) || !strings.HasPrefix(wt.Branch, BranchPrefix+"scheduled-") {
		return ErrScheduledWorktreeChanged
	}
	return git.RecordScheduledWorktree(ctx, wt, runID)
}

func (w *Worktrees) CleanScheduledWorktree(ctx context.Context, job ScheduledWorktreeCleanup) (string, string, error) {
	git, ok := w.cfg.Git.(scheduledWorktreeGit)
	if !ok || w.cfg.Folders == nil {
		return "", "", errors.New("automatic worktree cleanup is unavailable")
	}
	session, err := w.cfg.Sessions.GetSession(ctx, job.SessionID)
	if err != nil {
		return scheduledWorktreeResult(err)
	}
	wt := job.Worktree
	original := wt
	original.Removed = session.Worktree != nil && session.Worktree.Removed
	if session.Worktree == nil || *session.Worktree != original ||
		!safeCleanupWorktree(wt.Repo, w.cfg.Root, session.Cwd, wt) ||
		!strings.HasPrefix(wt.Branch, BranchPrefix+"scheduled-") {
		return scheduledWorktreeResult(ErrScheduledWorktreeChanged)
	}
	exists, err := w.cfg.Folders.FolderExists(wt.Path)
	if err != nil {
		return "", "", err
	}
	switch {
	case !exists && job.Status == "removing":
		if !session.Worktree.Removed {
			_, err = w.cfg.Sessions.RemoveWorktree(ctx, job.SessionID, func(current domain.Worktree) error {
				exists, err := w.cfg.Folders.FolderExists(wt.Path)
				if current != wt || exists {
					return ErrScheduledWorktreeChanged
				}
				return err
			})
		}
	case !exists || session.Worktree.Removed:
		return scheduledWorktreeResult(ErrScheduledWorktreeChanged)
	default:
		_, err = w.remove(ctx, job.SessionID, false, func(current domain.Worktree) error {
			if current != wt {
				return ErrScheduledWorktreeChanged
			}
			if err := w.scheduledWorktreeIdle(ctx, session.ID, wt.Path); err != nil {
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

func (w *Worktrees) scheduledWorktreeIdle(ctx context.Context, id domain.SessionID, path string) error {
	session, err := w.cfg.Sessions.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if session.Status == domain.StatusRunning || session.BackgroundTasks > 0 || session.Goal.Active() {
		return domain.ErrSessionBusy
	}
	if lister, ok := w.cfg.Sessions.(interface {
		ListSessions(context.Context) ([]domain.SessionSnapshot, error)
	}); ok {
		sessions, err := lister.ListSessions(ctx)
		if err != nil {
			return err
		}
		for _, other := range sessions {
			if other.ID != id && other.ArchivedAt.IsZero() && (other.Worktree == nil || !other.Worktree.Removed) &&
				pathWithin(canonicalWorktreePath(path), canonicalWorktreePath(other.Cwd)) {
				return errScheduledWorktreeShared
			}
		}
	}
	if lister, ok := w.cfg.Terminals.(interface{ List() []domain.Terminal }); ok {
		for _, terminal := range lister.List() {
			if terminal.Status == domain.TerminalRunning && pathWithin(canonicalWorktreePath(path), canonicalWorktreePath(terminal.Cwd)) {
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
	case errors.Is(err, ErrWorktreeDirty), errors.Is(err, ErrScheduledWorktreeChanged),
		errors.Is(err, errScheduledWorktreeShared), errors.Is(err, ErrSessionNotFound):
		return "retained", err.Error(), nil
	default:
		return "", "", err
	}
}

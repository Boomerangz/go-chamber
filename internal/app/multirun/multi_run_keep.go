package multirun

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type MultiRunCleanup struct {
	SessionID   domain.SessionID `json:"sessionId"`
	Title       string           `json:"title,omitempty"`
	Status      string           `json:"status,omitempty"`
	SnapshotRef string           `json:"snapshotRef,omitempty"`
	Head        string           `json:"head,omitempty"`
	Error       string           `json:"error,omitempty"`
}

type cleanupGit interface {
	SnapshotForCleanup(context.Context, domain.Worktree, string) (string, error)
	DeleteSnapshotBranch(context.Context, domain.Worktree, string) error
}

var errKeepShared = errors.New("another session uses this worktree")

func (s *MultiRuns) KeepMember(ctx context.Context, id string, sessionID domain.SessionID) error {
	git, ok := s.git.(cleanupGit)
	if !ok || s.worktrees == nil {
		return fmt.Errorf("%w: worktree cleanup is unavailable", ErrInvalidMultiRun)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	group, err := s.repo.GetMultiRun(ctx, id)
	if err != nil {
		return err
	}
	if group.Base == "" || sessionID == "" || groupUpdating(group, s.active) ||
		group.KeepStatus == "complete" || (group.KeptSessionID != "" && group.KeptSessionID != sessionID) {
		return fmt.Errorf("%w: select a finished result from an isolated group", ErrInvalidMultiRun)
	}
	members := slices.Clone(group.Runs)
	for _, fusion := range group.Fusions {
		members = append(members, fusion.MultiRunEntry)
	}
	winner := slices.IndexFunc(members, func(run MultiRunEntry) bool { return run.SessionID == sessionID })
	if winner < 0 {
		return fmt.Errorf("%w: the session does not belong to this group", ErrInvalidMultiRun)
	}
	if err := s.describeRun(ctx, &members[winner], false); err != nil {
		return err
	}
	chosen := members[winner]
	if !chosen.Ready || chosen.Session.Worktree == nil || chosen.Session.Worktree.Removed {
		return fmt.Errorf("%w: keep requires a completed result with a worktree", ErrInvalidMultiRun)
	}
	if group.KeptSessionID == "" {
		for _, member := range members {
			if member.SessionID != "" && member.SessionID != sessionID {
				group.Cleanup = append(group.Cleanup, MultiRunCleanup{SessionID: member.SessionID})
			}
		}
	}
	if len(group.Cleanup) == 0 {
		return fmt.Errorf("%w: the group has no other sessions to archive", ErrInvalidMultiRun)
	}
	var cancelled []string
	group.Fusions = slices.DeleteFunc(group.Fusions, func(entry FusionEntry) bool {
		if entry.Automatic && entry.Status == "waiting" {
			cancelled = append(cancelled, entry.ID)
			return true
		}
		return false
	})
	group.KeptSessionID, group.KeepStatus = sessionID, "running"
	if err := s.repo.SaveMultiRun(ctx, group); err != nil {
		return err
	}
	s.sessions.MultiRunMembershipChanged(sessionID)
	for _, fusionID := range cancelled {
		delete(s.active, fusionID)
	}
	s.active[id] = true
	go s.keepResult(git, group)
	return nil
}

func (s *MultiRuns) keepResult(git cleanupGit, group MultiRun) {
	defer s.finish(group.ID)
	for i := range group.Cleanup {
		report := &group.Cleanup[i]
		if report.Status != "" && report.Status != "failed" {
			continue
		}
		if s.ctx.Err() != nil {
			return
		}
		status, err := s.cleanCandidate(git, group, report)
		report.Status, report.Error = status, ""
		if err != nil {
			report.Status, report.Error = "failed", err.Error()
		}
		if err := s.repo.SaveMultiRun(s.ctx, group); err != nil {
			return
		}
	}
	group.KeepStatus = "complete"
	if slices.ContainsFunc(group.Cleanup, func(report MultiRunCleanup) bool { return report.Status == "failed" }) {
		group.KeepStatus = "partial"
	}
	_ = s.repo.SaveMultiRun(s.ctx, group)
}

func (s *MultiRuns) cleanCandidate(git cleanupGit, group MultiRun, report *MultiRunCleanup) (string, error) {
	session, err := s.sessions.GetSession(s.ctx, report.SessionID)
	if errors.Is(err, app.ErrSessionNotFound) {
		return "gone", nil
	}
	if err != nil {
		return "", err
	}
	report.Title = session.Title
	if fusionWorking(session) {
		return "", domain.ErrSessionBusy
	}
	archive := func(ctx context.Context) error {
		_, err := s.sessions.ArchiveSession(ctx, session.ID)
		return err
	}
	wt := session.Worktree
	if wt == nil || (wt.Removed && report.Head == "") {
		return "archived", archive(s.ctx)
	}
	if !app.SafeCleanupWorktree(group.Cwd, s.worktrees.Root(), session.Cwd, *wt) {
		return "", errors.New("the worktree is outside the group's managed worktrees")
	}
	shares, err := s.worktreeShared(session.ID, wt.Path)
	if err != nil {
		return "", err
	}
	if shares {
		return "shared", archive(s.ctx)
	}
	if !wt.Removed {
		// Once the snapshot and archival start, finish recording any removal
		// even if the server context is cancelled during the Git command.
		ctx := context.WithoutCancel(s.ctx)
		_, err := s.worktrees.RemoveWithHook(ctx, session.ID, true, func(current domain.Worktree) error {
			if current != *wt {
				return errors.New("the session changed worktrees during cleanup")
			}
			ref := fmt.Sprintf("refs/chamber/keep/%s/%s/%s", group.ID, session.ID, app.RandomID())
			head, err := git.SnapshotForCleanup(ctx, current, ref)
			if err != nil {
				return err
			}
			report.SnapshotRef, report.Head = ref, head
			if err := s.repo.SaveMultiRun(ctx, group); err != nil {
				return err
			}
			// A session can join a subfolder while Git builds the snapshot.
			shares, err := s.worktreeShared(session.ID, current.Path)
			if err != nil {
				return err
			}
			if shares {
				return errKeepShared
			}
			return archive(ctx)
		})
		if errors.Is(err, errKeepShared) {
			return "shared", archive(ctx)
		}
		if err != nil {
			return "", err
		}
	}
	return "removed", git.DeleteSnapshotBranch(s.ctx, *wt, report.Head)
}

func (s *MultiRuns) worktreeShared(id domain.SessionID, folder string) (bool, error) {
	sessions, err := s.sessions.ListSessions(s.ctx)
	if err != nil {
		return false, err
	}
	folder = app.CanonicalWorktreePath(folder)
	return slices.ContainsFunc(sessions, func(session domain.SessionSnapshot) bool {
		return session.ID != id && session.ArchivedAt.IsZero() && app.PathWithin(folder, app.CanonicalWorktreePath(session.Cwd))
	}), nil
}

package knowledge

import (
	"context"
	"errors"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrProjectPinSession = errors.New("open a Native session in this project to change pinned context")

func (k *ProjectKnowledge) WithSessions(sessions app.SessionRepo) *ProjectKnowledge {
	k.sessions = sessions
	return k
}

func (k *ProjectKnowledge) CanPin(ctx context.Context, scope ProjectKnowledgeScope, id domain.SessionID) (bool, error) {
	if k.sessions == nil || id == "" {
		return false, nil
	}
	session, err := k.sessions.Get(ctx, id)
	if errors.Is(err, app.ErrSessionNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if session.Agent != domain.AgentNative || session.ChatWorkspace != "" || !session.ArchivedAt.IsZero() ||
		(session.Worktree != nil && session.Worktree.Removed) {
		return false, nil
	}
	folder := session.Cwd
	if session.Worktree != nil {
		folder = session.Worktree.Repo
	}
	actual, err := k.Resolve(ctx, folder)
	if errors.Is(err, ErrProjectKnowledgeFolder) {
		return false, nil
	}
	return err == nil && actual.Folder == scope.Folder, err
}

func (k *ProjectKnowledge) Pins(ctx context.Context, scope ProjectKnowledgeScope, session domain.SessionID) ([]domain.ProjectEntry, error) {
	return k.repo.ListProjectPins(ctx, scope.Folder, session)
}

func (k *ProjectKnowledge) SetPin(ctx context.Context, scope ProjectKnowledgeScope, session domain.SessionID, entryID string, pinned bool) error {
	ok, err := k.CanPin(ctx, scope, session)
	if err != nil {
		return err
	}
	if !ok {
		return ErrProjectPinSession
	}
	entry, err := k.Get(ctx, scope, entryID)
	if err != nil {
		return err
	}
	if entry.Kind != domain.ProjectPlan && entry.Kind != domain.ProjectNote {
		return fmt.Errorf("%w: choose a note or plan to pin", domain.ErrInvalidProjectEntry)
	}
	return k.repo.SetProjectPin(ctx, scope.Folder, session, entryID, pinned)
}

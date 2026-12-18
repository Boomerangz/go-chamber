package knowledge

import (
	"context"
	"errors"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrProjectPlanSession = errors.New("choose a Native session in this project")

func (k *ProjectKnowledge) LinkPlanSession(ctx context.Context, scope ProjectKnowledgeScope, id string, revision int64, session domain.SessionID) (domain.ProjectEntry, error) {
	if id == "" || revision < 1 {
		return domain.ProjectEntry{}, fmt.Errorf("%w: plan ID and revision are required", domain.ErrInvalidProjectEntry)
	}
	if session != "" {
		ok, err := k.CanPin(ctx, scope, session)
		if err != nil {
			return domain.ProjectEntry{}, err
		}
		if !ok {
			return domain.ProjectEntry{}, ErrProjectPlanSession
		}
	}
	return k.repo.LinkProjectPlanSession(ctx, scope.Folder, id, revision, session, k.now().UTC())
}

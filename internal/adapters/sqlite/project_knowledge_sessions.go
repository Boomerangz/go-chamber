package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (r projectKnowledgeRepo) LinkProjectPlanSession(ctx context.Context, project, id string, revision int64, session domain.SessionID, now time.Time) (domain.ProjectEntry, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ProjectEntry{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	entry, err := getProjectEntry(ctx, tx, project, id)
	if err != nil {
		return domain.ProjectEntry{}, err
	}
	if entry.Kind != domain.ProjectPlan {
		return domain.ProjectEntry{}, fmt.Errorf("%w: only plans have linked sessions", domain.ErrInvalidProjectEntry)
	}
	if entry.Revision != revision {
		return domain.ProjectEntry{}, knowledge.ErrProjectEntryChanged
	}
	if session == entry.SessionID {
		return entry, nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE project_knowledge SET session_id=NULLIF(?, ''), revision=revision+1, updated_at=?
		WHERE id=? AND (?='' OR EXISTS (SELECT 1 FROM sessions WHERE id=?))`, session, formatTime(now), id, session, session)
	if err != nil {
		return domain.ProjectEntry{}, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return domain.ProjectEntry{}, err
	}
	if count == 0 {
		return domain.ProjectEntry{}, knowledge.ErrProjectPlanSession
	}
	entry.SessionID = session
	entry.Revision++
	entry.UpdatedAt = now
	return entry, tx.Commit()
}

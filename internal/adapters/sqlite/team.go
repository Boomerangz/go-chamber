package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *Store) TeamBoards() *TeamRepo {
	return &TeamRepo{db: s.db, read: s.read}
}

type TeamRepo struct {
	db   *sql.DB
	read *sql.DB
}

func (r *TeamRepo) reader() *sql.DB {
	if r.read != nil {
		return r.read
	}
	return r.db
}

func (r *TeamRepo) Board(ctx context.Context, root domain.SessionID) ([]domain.TeamTask, error) {
	return loadTeamBoard(ctx, r.reader(), root)
}

func loadTeamBoard(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, root domain.SessionID) ([]domain.TeamTask, error) {
	rows, err := q.QueryContext(ctx, `SELECT body FROM team_tasks WHERE root_session_id = ?`, root)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.TeamTask, 0)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var task domain.TeamTask
		if err := json.Unmarshal([]byte(raw), &task); err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := domain.ParseTeamTaskID(out[i].ID)
		b, _ := domain.ParseTeamTaskID(out[j].ID)
		return a < b
	})
	return out, nil
}

func (r *TeamRepo) CreateTask(ctx context.Context, root domain.SessionID, build func(id domain.TeamTaskID, existing []domain.TeamTask) (domain.TeamTask, error)) (domain.TeamTask, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.TeamTask{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO team_boards (root_session_id, next_id) VALUES (?, 1)`, root); err != nil {
		return domain.TeamTask{}, err
	}
	var nextID int
	if err := tx.QueryRowContext(ctx, `SELECT next_id FROM team_boards WHERE root_session_id = ?`, root).Scan(&nextID); err != nil {
		return domain.TeamTask{}, err
	}
	existing, err := loadTeamBoard(ctx, tx, root)
	if err != nil {
		return domain.TeamTask{}, err
	}
	id := domain.FormatTeamTaskID(nextID)
	task, err := build(id, existing)
	if err != nil {
		return domain.TeamTask{}, err
	}
	raw, err := json.Marshal(task)
	if err != nil {
		return domain.TeamTask{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE team_boards SET next_id = ? WHERE root_session_id = ?`, nextID+1, root); err != nil {
		return domain.TeamTask{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO team_tasks (root_session_id, id, revision, body, updated_at) VALUES (?, ?, ?, ?, ?)`,
		root, string(task.ID), task.Revision, string(raw), task.UpdatedAt.UTC().UnixNano(),
	); err != nil {
		return domain.TeamTask{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.TeamTask{}, err
	}
	return task, nil
}

func (r *TeamRepo) UpdateTask(ctx context.Context, root domain.SessionID, id domain.TeamTaskID, expectedRevision int64, mutate func(current domain.TeamTask, existing []domain.TeamTask) (domain.TeamTask, error)) (domain.TeamTask, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.TeamTask{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	existing, err := loadTeamBoard(ctx, tx, root)
	if err != nil {
		return domain.TeamTask{}, err
	}
	var current domain.TeamTask
	found := false
	for _, t := range existing {
		if t.ID == id {
			current = t
			found = true
			break
		}
	}
	if !found {
		return domain.TeamTask{}, nativecore.ErrTeamTaskNotFound
	}
	if current.Revision != expectedRevision {
		return domain.TeamTask{}, fmt.Errorf("%w: latest revision is %d", nativecore.ErrTeamTaskStale, current.Revision)
	}
	next, err := mutate(current, existing)
	if err != nil {
		return domain.TeamTask{}, err
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return domain.TeamTask{}, err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE team_tasks SET revision = ?, body = ?, updated_at = ? WHERE root_session_id = ? AND id = ? AND revision = ?`,
		next.Revision, string(raw), next.UpdatedAt.UTC().UnixNano(), root, string(id), expectedRevision,
	)
	if err != nil {
		return domain.TeamTask{}, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return domain.TeamTask{}, err
	}
	if affected == 0 {
		return domain.TeamTask{}, fmt.Errorf("%w: concurrent team task update", nativecore.ErrTeamTaskStale)
	}
	if err := tx.Commit(); err != nil {
		return domain.TeamTask{}, err
	}
	return next, nil
}

var _ nativecore.TeamRepo = (*TeamRepo)(nil)

package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app/multirun"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type multiRunRepo struct{ db *sql.DB }

func (s *Store) MultiRuns() multirun.MultiRunRepo { return multiRunRepo{s.db} }

func (r multiRunRepo) SaveMultiRun(ctx context.Context, group multirun.MultiRun) error {
	body, err := json.Marshal(group)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO multi_runs (id, body) VALUES (?, ?) ON CONFLICT(id) DO UPDATE SET body=excluded.body`, group.ID, body)
	return err
}

func (r multiRunRepo) GetMultiRun(ctx context.Context, id string) (multirun.MultiRun, error) {
	var body []byte
	err := r.db.QueryRowContext(ctx, `SELECT body FROM multi_runs WHERE id = ?`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return multirun.MultiRun{}, multirun.ErrMultiRunNotFound
	}
	if err != nil {
		return multirun.MultiRun{}, err
	}
	var group multirun.MultiRun
	err = json.Unmarshal(body, &group)
	return group, err
}

func (r multiRunRepo) ActiveMultiRunForSession(ctx context.Context, session domain.SessionID) (string, error) {
	var id string
	err := r.db.QueryRowContext(ctx, `
		SELECT id FROM multi_runs
		WHERE COALESCE(json_extract(body, '$.keptSessionId'), '') = ''
		  AND (
		    EXISTS (SELECT 1 FROM json_each(body, '$.runs') WHERE json_extract(value, '$.sessionId') = ?)
		    OR EXISTS (SELECT 1 FROM json_each(body, '$.fusions') WHERE json_extract(value, '$.sessionId') = ?)
		  )
		ORDER BY rowid DESC LIMIT 1`, session, session).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return id, err
}

func (r multiRunRepo) MultiRunMembership(ctx context.Context) (map[domain.SessionID]multirun.MultiRunMembership, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT json_extract(member.value, '$.sessionId'), groups.id,
		       json_extract(groups.body, '$.name'), json_extract(groups.body, '$.cwd')
		FROM multi_runs AS groups,
		     json_each(json_array(json_extract(groups.body, '$.runs'), json_extract(groups.body, '$.fusions'))) AS roles,
		     json_each(roles.value) AS member
		WHERE COALESCE(json_extract(groups.body, '$.keptSessionId'), '') = ''
		  AND COALESCE(json_extract(member.value, '$.sessionId'), '') <> ''
		ORDER BY groups.rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := make(map[domain.SessionID]multirun.MultiRunMembership)
	for rows.Next() {
		var id domain.SessionID
		var group multirun.MultiRunMembership
		if err := rows.Scan(&id, &group.ID, &group.Name, &group.Cwd); err != nil {
			return nil, err
		}
		if _, exists := members[id]; !exists {
			members[id] = group
		}
	}
	return members, rows.Err()
}

func (r multiRunRepo) ListMultiRuns(ctx context.Context) ([]multirun.MultiRun, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT body FROM multi_runs ORDER BY rowid DESC LIMIT 60`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []multirun.MultiRun{}
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var group multirun.MultiRun
		if err := json.Unmarshal(body, &group); err != nil {
			return nil, err
		}
		group.Prompt, group.Runs = "", nil
		group.Prompts = nil
		group.PromptImages, group.ImageSource = nil, ""
		group.OfficeSource = ""
		group.Fusions = nil
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

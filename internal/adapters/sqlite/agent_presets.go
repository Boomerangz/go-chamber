package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type agentPresetRepo struct{ db *sql.DB }

func (s *Store) AgentPresets() extensions.AgentPresetRepo { return agentPresetRepo{s.db} }

func (r agentPresetRepo) ListAgentPresets(ctx context.Context, project string) ([]domain.AgentPreset, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT body FROM agent_presets WHERE project = ? ORDER BY id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.AgentPreset{}
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var preset domain.AgentPreset
		if err := json.Unmarshal(body, &preset); err != nil {
			return nil, err
		}
		out = append(out, preset)
	}
	return out, rows.Err()
}

func (r agentPresetRepo) SaveAgentPreset(ctx context.Context, project string, preset domain.AgentPreset) error {
	body, err := json.Marshal(preset)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO agent_presets (project, id, body) VALUES (?, ?, ?)
		ON CONFLICT(project, id) DO UPDATE SET body=excluded.body`, project, string(preset.ID), body)
	return err
}

func (r agentPresetRepo) DeleteAgentPreset(ctx context.Context, project, id string) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM agent_presets WHERE project = ? AND id = ?`, project, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return app.ErrPresetNotFound
	}
	return nil
}

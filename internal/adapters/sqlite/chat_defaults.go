package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app"
)

type chatDefaultsRepo struct{ db *sql.DB }

func (s *Store) ChatDefaults() app.ChatDefaultsRepo { return chatDefaultsRepo{s.db} }

func (r chatDefaultsRepo) LoadChatDefaults(ctx context.Context) (app.ChatDefaults, error) {
	var defaults app.ChatDefaults
	err := r.db.QueryRowContext(ctx, `SELECT agent, model, effort, step_limit FROM chat_defaults WHERE singleton=1`).Scan(&defaults.Agent, &defaults.Model, &defaults.Effort, &defaults.StepLimit)
	if errors.Is(err, sql.ErrNoRows) {
		return defaults, nil
	}
	return defaults, err
}

func (r chatDefaultsRepo) SaveChatDefaults(ctx context.Context, defaults app.ChatDefaults) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO chat_defaults (singleton, agent, model, effort, step_limit) VALUES (1, ?, ?, ?, ?)
		ON CONFLICT(singleton) DO UPDATE SET agent=excluded.agent, model=excluded.model, effort=excluded.effort, step_limit=excluded.step_limit`, defaults.Agent, defaults.Model, defaults.Effort, defaults.StepLimit)
	return err
}

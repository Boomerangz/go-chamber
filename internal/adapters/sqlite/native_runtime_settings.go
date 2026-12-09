package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app"
)

type nativeRuntimeSettingsRepo struct{ db, read *sql.DB }

func (s *Store) NativeRuntimeSettings() app.NativeRuntimeSettingsRepo {
	return nativeRuntimeSettingsRepo{s.db, s.read}
}

func (r nativeRuntimeSettingsRepo) LoadTurnStepLimit(ctx context.Context) (int, error) {
	var limit int
	err := r.read.QueryRowContext(ctx, `SELECT turn_step_limit FROM native_runtime_settings WHERE singleton=1`).Scan(&limit)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return limit, err
}

func (r nativeRuntimeSettingsRepo) SaveTurnStepLimit(ctx context.Context, limit int) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO native_runtime_settings (singleton, turn_step_limit) VALUES (1, ?)
		ON CONFLICT(singleton) DO UPDATE SET turn_step_limit=excluded.turn_step_limit`, limit)
	return err
}

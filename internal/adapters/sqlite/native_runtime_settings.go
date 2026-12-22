package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

type nativeRuntimeSettingsRepo struct{ db, read *sql.DB }

func (s *Store) NativeRuntimeSettings() nativecore.NativeRuntimeSettingsRepo {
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

func (r nativeRuntimeSettingsRepo) LoadPersistentShell(ctx context.Context) (bool, error) {
	var on int
	err := r.read.QueryRowContext(ctx, `SELECT persistent_shell FROM native_runtime_settings WHERE singleton=1`).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return on != 0, err
}

func (r nativeRuntimeSettingsRepo) SavePersistentShell(ctx context.Context, on bool) error {
	val := 0
	if on {
		val = 1
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO native_runtime_settings (singleton, turn_step_limit, persistent_shell) VALUES (1, 100, ?)
		ON CONFLICT(singleton) DO UPDATE SET persistent_shell=excluded.persistent_shell`, val)
	return err
}

func (r nativeRuntimeSettingsRepo) LoadRetryMaxAttempts(ctx context.Context) (int, error) {
	var n int
	err := r.read.QueryRowContext(ctx, `SELECT retry_max_attempts FROM native_runtime_settings WHERE singleton=1`).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

func (r nativeRuntimeSettingsRepo) SaveRetryMaxAttempts(ctx context.Context, n int) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO native_runtime_settings (singleton, turn_step_limit, retry_max_attempts) VALUES (1, 100, ?)
		ON CONFLICT(singleton) DO UPDATE SET retry_max_attempts=excluded.retry_max_attempts`, n)
	return err
}

func (r nativeRuntimeSettingsRepo) LoadGoalMaxAutoTurns(ctx context.Context) (int, error) {
	var n int
	err := r.read.QueryRowContext(ctx, `SELECT max_auto_turns FROM native_goal_settings WHERE singleton=1`).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

func (r nativeRuntimeSettingsRepo) SaveGoalMaxAutoTurns(ctx context.Context, n int) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO native_goal_settings (singleton, max_auto_turns) VALUES (1, ?)
		ON CONFLICT(singleton) DO UPDATE SET max_auto_turns=excluded.max_auto_turns`, n)
	return err
}

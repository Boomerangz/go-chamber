package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeCompactionRepo struct{ db, read *sql.DB }
type nativeHooksRepo struct{ db, read *sql.DB }
type nativeSessionOverridesRepo struct{ db, read *sql.DB }

func (s *Store) NativeCompaction() nativecore.NativeCompactionRepo {
	return nativeCompactionRepo{s.db, s.read}
}

func (s *Store) NativeHooks() nativecore.NativeHooksRepo {
	return nativeHooksRepo{s.db, s.read}
}

func (s *Store) NativeSessionOverrides() nativecore.NativeSessionOverridesRepo {
	return nativeSessionOverridesRepo{s.db, s.read}
}

func (r nativeCompactionRepo) LoadNativeCompaction(ctx context.Context, project string) (*domain.NativeCompactionOverride, error) {
	var body string
	err := r.read.QueryRowContext(ctx, `SELECT body FROM native_compaction_settings WHERE project = ?`, project).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ov domain.NativeCompactionOverride
	if err := json.Unmarshal([]byte(body), &ov); err != nil {
		return nil, err
	}
	return &ov, nil
}

func (r nativeCompactionRepo) SaveNativeCompaction(ctx context.Context, project string, ov domain.NativeCompactionOverride) error {
	raw, err := json.Marshal(ov)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO native_compaction_settings (project, body) VALUES (?, ?)
		ON CONFLICT(project) DO UPDATE SET body = excluded.body`, project, string(raw))
	return err
}

func (r nativeCompactionRepo) DeleteNativeCompaction(ctx context.Context, project string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM native_compaction_settings WHERE project = ?`, project)
	return err
}

func (r nativeHooksRepo) ListNativeHooks(ctx context.Context, project string) ([]domain.NativeHook, error) {
	rows, err := r.read.QueryContext(ctx, `SELECT body FROM native_hooks WHERE project = ? ORDER BY id`, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.NativeHook
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var hook domain.NativeHook
		if err := json.Unmarshal([]byte(body), &hook); err != nil {
			return nil, err
		}
		out = append(out, hook)
	}
	return out, rows.Err()
}

func (r nativeHooksRepo) SaveNativeHook(ctx context.Context, project string, hook domain.NativeHook) error {
	raw, err := json.Marshal(hook)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO native_hooks (project, id, body) VALUES (?, ?, ?)
		ON CONFLICT(project, id) DO UPDATE SET body = excluded.body`, project, hook.ID, string(raw))
	return err
}

func (r nativeHooksRepo) DeleteNativeHook(ctx context.Context, project, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM native_hooks WHERE project = ? AND id = ?`, project, id)
	return err
}

func (r nativeSessionOverridesRepo) LoadNativeSessionOverrides(ctx context.Context, id domain.SessionID) (domain.NativeSessionOverrides, error) {
	var body string
	err := r.read.QueryRowContext(ctx, `SELECT body FROM native_session_overrides WHERE session_id = ?`, string(id)).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.NativeSessionOverrides{}, nil
	}
	if err != nil {
		return domain.NativeSessionOverrides{}, err
	}
	var ov domain.NativeSessionOverrides
	if err := json.Unmarshal([]byte(body), &ov); err != nil {
		return domain.NativeSessionOverrides{}, err
	}
	return ov, nil
}

func (r nativeSessionOverridesRepo) SaveNativeSessionOverrides(ctx context.Context, id domain.SessionID, ov domain.NativeSessionOverrides) error {
	raw, err := json.Marshal(ov)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `
		INSERT INTO native_session_overrides (session_id, body) VALUES (?, ?)
		ON CONFLICT(session_id) DO UPDATE SET body = excluded.body`, string(id), string(raw))
	return err
}

func (r nativeSessionOverridesRepo) DeleteNativeSessionOverrides(ctx context.Context, id domain.SessionID) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM native_session_overrides WHERE session_id = ?`, string(id))
	return err
}

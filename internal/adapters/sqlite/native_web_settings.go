package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

type nativeWebSettingsRepo struct{ db, read *sql.DB }

func (s *Store) NativeWebSettings() nativecore.NativeWebSettingsRepo {
	return nativeWebSettingsRepo{s.db, s.read}
}

func (r nativeWebSettingsRepo) GetNativeWebSettings(ctx context.Context) (nativecore.NativeWebSettingsValue, error) {
	var v nativecore.NativeWebSettingsValue
	var enabled, fetchEnabled int
	err := r.read.QueryRowContext(ctx, `SELECT enabled, fetch_enabled, provider, endpoint, credential_env, timeout_seconds, fetch_timeout_seconds, max_results
		FROM native_web_settings WHERE singleton=1`).Scan(
		&enabled, &fetchEnabled, &v.Provider, &v.Endpoint, &v.CredentialEnv, &v.TimeoutSeconds, &v.FetchTimeoutSeconds, &v.MaxResults,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nativecore.DefaultNativeWebSettings(), nil
	}
	if err != nil {
		return nativecore.NativeWebSettingsValue{}, err
	}
	v.Enabled = enabled != 0
	v.FetchEnabled = fetchEnabled != 0
	return v, nil
}

func (r nativeWebSettingsRepo) SaveNativeWebSettings(ctx context.Context, v nativecore.NativeWebSettingsValue) error {
	enabled, fetchEnabled := 0, 0
	if v.Enabled {
		enabled = 1
	}
	if v.FetchEnabled {
		fetchEnabled = 1
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO native_web_settings
		(singleton, enabled, fetch_enabled, provider, endpoint, credential_env, timeout_seconds, fetch_timeout_seconds, max_results)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(singleton) DO UPDATE SET
			enabled=excluded.enabled,
			fetch_enabled=excluded.fetch_enabled,
			provider=excluded.provider,
			endpoint=excluded.endpoint,
			credential_env=excluded.credential_env,
			timeout_seconds=excluded.timeout_seconds,
			fetch_timeout_seconds=excluded.fetch_timeout_seconds,
			max_results=excluded.max_results`,
		enabled, fetchEnabled, v.Provider, v.Endpoint, v.CredentialEnv, v.TimeoutSeconds, v.FetchTimeoutSeconds, v.MaxResults,
	)
	return err
}

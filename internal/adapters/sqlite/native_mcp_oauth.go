package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
)

type nativeMCPOAuthRepo struct{ db *sql.DB }
type nativeSkillPrefRepo struct{ db *sql.DB }

func (s *Store) NativeMCPOAuth() extensions.MCPOAuthTokenRepo { return nativeMCPOAuthRepo{s.db} }
func (s *Store) NativeSkillPrefs() extensions.SkillPrefRepo   { return nativeSkillPrefRepo{s.db} }

func (r nativeMCPOAuthRepo) GetMCPOAuthToken(ctx context.Context, serverKey string) (*extensions.MCPOAuthToken, error) {
	var (
		t         extensions.MCPOAuthToken
		expiresNs int64
		updatedNs int64
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT server_key, server_url, client_id, token_endpoint, access_token, refresh_token, token_type, scope, expires_at, updated_at
		FROM native_mcp_oauth_tokens WHERE server_key = ?`, serverKey).Scan(
		&t.ServerKey, &t.ServerURL, &t.ClientID, &t.TokenEndpoint,
		&t.AccessToken, &t.RefreshToken, &t.TokenType, &t.Scope, &expiresNs, &updatedNs,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if expiresNs > 0 {
		t.ExpiresAt = time.Unix(0, expiresNs).UTC()
	}
	t.UpdatedAt = time.Unix(0, updatedNs).UTC()
	return &t, nil
}

func (r nativeMCPOAuthRepo) SaveMCPOAuthToken(ctx context.Context, tok extensions.MCPOAuthToken) error {
	var expiresNs int64
	if !tok.ExpiresAt.IsZero() {
		expiresNs = tok.ExpiresAt.UTC().UnixNano()
	}
	updated := tok.UpdatedAt
	if updated.IsZero() {
		updated = time.Now().UTC()
	}
	tokenType := tok.TokenType
	if tokenType == "" {
		tokenType = "Bearer"
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO native_mcp_oauth_tokens (
			server_key, server_url, client_id, token_endpoint, access_token, refresh_token, token_type, scope, expires_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(server_key) DO UPDATE SET
			server_url = excluded.server_url,
			client_id = excluded.client_id,
			token_endpoint = excluded.token_endpoint,
			access_token = excluded.access_token,
			refresh_token = excluded.refresh_token,
			token_type = excluded.token_type,
			scope = excluded.scope,
			expires_at = excluded.expires_at,
			updated_at = excluded.updated_at`,
		tok.ServerKey, tok.ServerURL, tok.ClientID, tok.TokenEndpoint,
		tok.AccessToken, tok.RefreshToken, tokenType, tok.Scope,
		expiresNs, updated.UTC().UnixNano(),
	)
	return err
}

func (r nativeMCPOAuthRepo) DeleteMCPOAuthToken(ctx context.Context, serverKey string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM native_mcp_oauth_tokens WHERE server_key = ?`, serverKey)
	return err
}

func (r nativeMCPOAuthRepo) ListMCPOAuthKeys(ctx context.Context) (map[string]bool, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT server_key FROM native_mcp_oauth_tokens`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		out[key] = true
	}
	return out, rows.Err()
}

func (r nativeSkillPrefRepo) DisabledSkills(ctx context.Context) (map[string]bool, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT name FROM native_skill_prefs WHERE disabled = 1`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

func (r nativeSkillPrefRepo) SetSkillDisabled(ctx context.Context, name string, disabled bool) error {
	if !disabled {
		_, err := r.db.ExecContext(ctx, `DELETE FROM native_skill_prefs WHERE name = ?`, name)
		return err
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO native_skill_prefs (name, disabled) VALUES (?, 1)
		ON CONFLICT(name) DO UPDATE SET disabled = 1`, name)
	return err
}

func (r nativeSkillPrefRepo) ProjectSkillPrefs(ctx context.Context, project string) (map[string]bool, error) {
	if project == "" {
		return map[string]bool{}, nil
	}
	rows, err := r.db.QueryContext(ctx, `SELECT name, enabled FROM native_skill_project_prefs WHERE project = ?`, project)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		var enabled int
		if err := rows.Scan(&name, &enabled); err != nil {
			return nil, err
		}
		out[name] = enabled != 0
	}
	return out, rows.Err()
}

func (r nativeSkillPrefRepo) SetProjectSkillPref(ctx context.Context, project, name string, enabled *bool) error {
	if enabled == nil {
		_, err := r.db.ExecContext(ctx, `DELETE FROM native_skill_project_prefs WHERE project = ? AND name = ?`, project, name)
		return err
	}
	val := 0
	if *enabled {
		val = 1
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO native_skill_project_prefs (project, name, enabled) VALUES (?, ?, ?)
		ON CONFLICT(project, name) DO UPDATE SET enabled = excluded.enabled`, project, name, val)
	return err
}

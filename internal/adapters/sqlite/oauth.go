package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
)

func (s *Store) OAuthTokens() app.OAuthTokens { return oauthTokens{s.db} }

type oauthTokens struct{ db *sql.DB }

func (r oauthTokens) PutToken(ctx context.Context, key string, g app.OAuthGrant) error {
	_, err := r.db.ExecContext(ctx, `INSERT OR REPLACE INTO oauth_tokens (key, client, resource, expires) VALUES (?,?,?,?)`,
		key, g.Client, g.Resource, g.Expires.UnixNano())
	return err
}

func (r oauthTokens) Token(ctx context.Context, key string) (app.OAuthGrant, bool, error) {
	return scanGrant(r.db.QueryRowContext(ctx, `SELECT client, resource, expires FROM oauth_tokens WHERE key = ?`, key))
}

func (r oauthTokens) TakeToken(ctx context.Context, key string) (app.OAuthGrant, bool, error) {
	return scanGrant(r.db.QueryRowContext(ctx, `DELETE FROM oauth_tokens WHERE key = ? RETURNING client, resource, expires`, key))
}

func (r oauthTokens) DeleteTokensExpiredBy(ctx context.Context, t time.Time) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE expires <= ?`, t.UnixNano())
	return err
}

func scanGrant(row *sql.Row) (app.OAuthGrant, bool, error) {
	var g app.OAuthGrant
	var expires int64
	err := row.Scan(&g.Client, &g.Resource, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return app.OAuthGrant{}, false, nil
	}
	if err != nil {
		return app.OAuthGrant{}, false, err
	}
	g.Expires = time.Unix(0, expires)
	return g, true, nil
}

// LinkedClients lists, in order, the clients holding a token live at now.
func (r oauthTokens) LinkedClients(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT DISTINCT client FROM oauth_tokens WHERE expires > ? ORDER BY client`, now.UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r oauthTokens) DeleteClientTokens(ctx context.Context, client string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM oauth_tokens WHERE client = ?`, client)
	return err
}

func (r oauthTokens) PutClient(ctx context.Context, c app.OAuthClient) error {
	uris, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT OR REPLACE INTO oauth_clients (id, name, redirect_uris, created) VALUES (?,?,?,?)`,
		c.ID, c.Name, string(uris), c.Created.UnixNano())
	return err
}

func (r oauthTokens) Client(ctx context.Context, id string) (app.OAuthClient, bool, error) {
	c, err := scanClient(r.db.QueryRowContext(ctx, `SELECT id, name, redirect_uris, created FROM oauth_clients WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return app.OAuthClient{}, false, nil
	}
	return c, err == nil, err
}

func (r oauthTokens) DeleteClient(ctx context.Context, id string) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM oauth_clients WHERE id = ?`, id)
	return err
}

func (r oauthTokens) ListClients(ctx context.Context) ([]app.OAuthClient, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, name, redirect_uris, created FROM oauth_clients ORDER BY created`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.OAuthClient{}
	for rows.Next() {
		c, err := scanClient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanClient(row interface{ Scan(...any) error }) (app.OAuthClient, error) {
	var c app.OAuthClient
	var uris string
	var created int64
	if err := row.Scan(&c.ID, &c.Name, &uris, &created); err != nil {
		return app.OAuthClient{}, err
	}
	c.Created = time.Unix(0, created).UTC()
	return c, json.Unmarshal([]byte(uris), &c.RedirectURIs)
}

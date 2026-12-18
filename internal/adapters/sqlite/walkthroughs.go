package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app/review"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type walkthroughRepo struct{ db *sql.DB }

func (s *Store) Walkthroughs() review.WalkthroughCache { return walkthroughRepo{s.db} }

func (r walkthroughRepo) LoadWalkthrough(ctx context.Context, id domain.SessionID, lookup review.WalkthroughLookup) (*review.WalkthroughRecord, error) {
	q := `SELECT digest, language, body FROM walkthroughs WHERE session_id = ? AND scope = ? AND pull_request_url = ?`
	args := []any{id, lookup.Scope, lookup.PullRequestURL}
	if lookup.Model != "" {
		q += ` AND model = ?`
		args = append(args, lookup.Model)
	}
	if lookup.Language != "" {
		q += ` AND language = ?`
		args = append(args, lookup.Language)
	}
	if lookup.Digest != "" {
		q += ` AND digest = ?`
		args = append(args, lookup.Digest)
	}
	q += ` ORDER BY rowid DESC LIMIT 1`
	var record review.WalkthroughRecord
	var language string
	var body []byte
	err := r.db.QueryRowContext(ctx, q, args...).Scan(&record.Digest, &language, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &record.State); err != nil {
		return nil, err
	}
	record.State.Language = language
	return &record, nil
}

func (r walkthroughRepo) SaveWalkthrough(ctx context.Context, id domain.SessionID, record review.WalkthroughRecord) error {
	body, err := json.Marshal(record.State)
	if err != nil {
		return err
	}
	var url string
	if subject := record.State.PullRequest; subject != nil {
		url = subject.URL
	}
	_, err = r.db.ExecContext(ctx, `INSERT OR REPLACE INTO walkthroughs (session_id, scope, pull_request_url, model, language, digest, body) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, record.State.Scope, url, record.State.Model, record.State.Language, record.Digest, body)
	return err
}

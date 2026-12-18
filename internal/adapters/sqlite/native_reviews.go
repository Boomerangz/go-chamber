package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/review"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeReviewRepo struct{ db, read *sql.DB }

func (s *Store) NativeReviews() app.NativeReviewRepo { return nativeReviewRepo{s.db, s.read} }

func (r nativeReviewRepo) SaveNativeReview(ctx context.Context, link app.NativeReviewLink) error {
	state := ""
	if link.Auto != nil {
		raw, err := json.Marshal(link.Auto)
		if err != nil {
			return err
		}
		state = string(raw)
	}
	pullRequest := ""
	if link.PullRequest != nil {
		raw, err := json.Marshal(link.PullRequest)
		if err != nil {
			return err
		}
		pullRequest = string(raw)
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO native_reviews (review_id, source_id, scope, auto_state, pull_request, pull_request_snapshot) VALUES (?, ?, ?, ?, ?, ?)`,
		link.ReviewID, link.SourceID, link.Scope, state, pullRequest, link.PullRequestSnapshot)
	return err
}

func (r nativeReviewRepo) SaveNativeAutoReview(ctx context.Context, id domain.SessionID, state app.NativeAutoReview) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `UPDATE native_reviews SET auto_state = ? WHERE review_id = ? AND auto_state <> ''`, string(raw), id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return review.ErrAutoReviewNotFound
	}
	return err
}

// InterruptNativeAutoReviews makes an unfinished run visible after a server
// restart without replaying a turn whose tools may already have run.
func (s *Store) InterruptNativeAutoReviews(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE native_reviews SET auto_state = json_set(auto_state, '$.status', 'interrupted')
		WHERE auto_state <> '' AND json_extract(auto_state, '$.status') IN ('reviewing', 'implementing')`)
	return err
}

func (r nativeReviewRepo) NativeReviewsFor(ctx context.Context, id domain.SessionID) ([]app.NativeReviewLink, error) {
	rows, err := r.read.QueryContext(ctx, `
		SELECT src.id, reviewer.id, src.title, reviewer.title, nr.scope, nr.auto_state, nr.pull_request, nr.pull_request_snapshot
		FROM native_reviews nr
		JOIN sessions src ON src.id = nr.source_id
		JOIN sessions reviewer ON reviewer.id = nr.review_id
		WHERE nr.source_id = ? OR nr.review_id = ?
		ORDER BY nr.rowid DESC`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	links := []app.NativeReviewLink{}
	for rows.Next() {
		var link app.NativeReviewLink
		var auto, pullRequest string
		if err := rows.Scan(&link.SourceID, &link.ReviewID, &link.SourceTitle, &link.ReviewTitle, &link.Scope, &auto, &pullRequest, &link.PullRequestSnapshot); err != nil {
			return nil, err
		}
		if auto != "" {
			if err := json.Unmarshal([]byte(auto), &link.Auto); err != nil {
				return nil, err
			}
		}
		if pullRequest != "" {
			if err := json.Unmarshal([]byte(pullRequest), &link.PullRequest); err != nil {
				return nil, err
			}
		}
		links = append(links, link)
	}
	return links, rows.Err()
}

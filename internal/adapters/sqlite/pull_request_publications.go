package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app/githost"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type publicationJournal[Scope ~string] struct {
	db                    *sql.DB
	load, reserve, finish string
}

func (s *Store) PullRequestPublications() githost.PullRequestPublicationJournal {
	return publicationJournal[domain.SessionID]{db: s.db,
		load:    `SELECT fingerprint, receipt FROM pull_request_publications WHERE session_id = ? AND publication_id = ?`,
		reserve: `INSERT INTO pull_request_publications (session_id, publication_id, fingerprint) VALUES (?, ?, ?) ON CONFLICT(session_id, publication_id) DO NOTHING`,
		finish:  `UPDATE pull_request_publications SET receipt = ? WHERE session_id = ? AND publication_id = ? AND receipt = ''`,
	}
}

func (s *Store) GitBoardPublications() githost.GitBoardPublicationJournal {
	return publicationJournal[string]{db: s.db,
		load:    `SELECT fingerprint, receipt FROM git_board_publications WHERE item_url = ? AND publication_id = ?`,
		reserve: `INSERT INTO git_board_publications (item_url, publication_id, fingerprint) VALUES (?, ?, ?) ON CONFLICT(item_url, publication_id) DO NOTHING`,
		finish:  `UPDATE git_board_publications SET receipt = ? WHERE item_url = ? AND publication_id = ? AND receipt = ''`,
	}
}

func (r publicationJournal[Scope]) Load(ctx context.Context, scope Scope, key string) (*githost.PullRequestPublicationRecord, error) {
	var record githost.PullRequestPublicationRecord
	var raw string
	err := r.db.QueryRowContext(ctx, r.load, scope, key).Scan(&record.Fingerprint, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if raw == "" {
		record.Receipt.Status = "pending"
	} else if err := json.Unmarshal([]byte(raw), &record.Receipt); err != nil {
		return nil, err
	}
	return &record, nil
}

func (r publicationJournal[Scope]) Reserve(ctx context.Context, scope Scope, key, fingerprint string) (bool, error) {
	result, err := r.db.ExecContext(ctx, r.reserve, scope, key, fingerprint)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (r publicationJournal[Scope]) Finish(ctx context.Context, scope Scope, key string, receipt githost.PullRequestPublicationReceipt) error {
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, r.finish, string(raw), scope, key)
	return err
}

func (s *Store) InterruptPullRequestPublications(ctx context.Context) error {
	const receipt = `{"status":"unknown","message":"The server restarted before recording a receipt. Check the item on its Git host before trying again."}`
	if _, err := s.db.ExecContext(ctx, `UPDATE pull_request_publications SET receipt = ? WHERE receipt = ''`, receipt); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE git_board_publications SET receipt = ? WHERE receipt = ''`, receipt)
	return err
}

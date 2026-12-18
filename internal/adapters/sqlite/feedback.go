package sqlite

import (
	"context"
	"database/sql"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *Store) Feedback() *FeedbackRepo {
	return &FeedbackRepo{db: s.db, read: s.read}
}

type FeedbackRepo struct {
	db   *sql.DB
	read *sql.DB
}

func (r *FeedbackRepo) reader() *sql.DB {
	if r.read != nil {
		return r.read
	}
	return r.db
}

func (r *FeedbackRepo) List(ctx context.Context, session domain.SessionID) ([]domain.FeedbackEntry, error) {
	rows, err := r.reader().QueryContext(ctx,
		`SELECT session_id, target, item_id, rating, note, created_at, updated_at
		 FROM feedback WHERE session_id = ? ORDER BY created_at, item_id`, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.FeedbackEntry
	for rows.Next() {
		var e domain.FeedbackEntry
		var createdAt, updatedAt string
		if err := rows.Scan(&e.SessionID, &e.Target, &e.ItemID, &e.Rating, &e.Note, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		e.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		e.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r *FeedbackRepo) Put(ctx context.Context, entry domain.FeedbackEntry) (domain.FeedbackEntry, error) {
	now := entry.UpdatedAt.UTC().Format(time.RFC3339Nano)
	created := entry.CreatedAt.UTC().Format(time.RFC3339Nano)
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO feedback (session_id, target, item_id, rating, note, created_at, updated_at)
		 VALUES (?,?,?,?,?,?,?)
		 ON CONFLICT(session_id, target, item_id) DO UPDATE SET
		   rating = excluded.rating,
		   note = excluded.note,
		   updated_at = excluded.updated_at`,
		entry.SessionID, string(entry.Target), string(entry.ItemID), string(entry.Rating), entry.Note, created, now)
	if err != nil {
		return domain.FeedbackEntry{}, err
	}
	// Read back to preserve original created_at on update.
	var cStr, uStr string
	err = r.reader().QueryRowContext(ctx,
		`SELECT created_at, updated_at FROM feedback WHERE session_id=? AND target=? AND item_id=?`,
		entry.SessionID, string(entry.Target), string(entry.ItemID)).Scan(&cStr, &uStr)
	if err == nil {
		entry.CreatedAt, _ = time.Parse(time.RFC3339Nano, cStr)
		entry.UpdatedAt, _ = time.Parse(time.RFC3339Nano, uStr)
	}
	return entry, nil
}

func (r *FeedbackRepo) Delete(ctx context.Context, session domain.SessionID, target domain.FeedbackTarget, itemID domain.ItemID) error {
	_, err := r.db.ExecContext(ctx,
		`DELETE FROM feedback WHERE session_id = ? AND target = ? AND item_id = ?`,
		session, string(target), string(itemID))
	return err
}

// LatestItem implements knowledge.FeedbackTargetReader.
func (s *Store) LatestItem(ctx context.Context, session domain.SessionID, itemID domain.ItemID) (*domain.Item, error) {
	return (eventLog{db: s.db, read: s.read}).HandoffItem(ctx, session, itemID)
}

var _ knowledge.FeedbackRepo = (*FeedbackRepo)(nil)

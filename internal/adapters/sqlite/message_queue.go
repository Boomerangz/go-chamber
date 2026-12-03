package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type messageQueueRepo struct{ db, read *sql.DB }

func (s *Store) MessageQueue() app.MessageQueueRepo { return messageQueueRepo{s.db, s.read} }

const queuedMessageColumns = `id, text, images, state, error, scheduled, goal_budget, model, effort`

func scanQueuedMessage(row interface{ Scan(...any) error }) (*app.QueuedMessage, error) {
	var message app.QueuedMessage
	var images []byte
	if err := row.Scan(&message.ID, &message.Text, &images, &message.State, &message.Error, &message.Scheduled, &message.GoalBudget, &message.Model, &message.Effort); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(images, &message.Images); err != nil {
		return nil, err
	}
	return &message, nil
}

func (r messageQueueRepo) AddQueuedMessage(ctx context.Context, id domain.SessionID, message app.QueuedMessage) error {
	images, err := json.Marshal(message.Images)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO message_queue(session_id, id, text, images) VALUES (?, ?, ?, ?)`, id, message.ID, message.Text, string(images))
	return err
}

func (r messageQueueRepo) ListQueuedMessages(ctx context.Context, id domain.SessionID) ([]app.QueuedMessage, error) {
	rows, err := r.read.QueryContext(ctx, `SELECT `+queuedMessageColumns+` FROM message_queue WHERE session_id = ? ORDER BY seq`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []app.QueuedMessage{}
	for rows.Next() {
		message, err := scanQueuedMessage(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, *message)
	}
	return messages, rows.Err()
}

func (r messageQueueRepo) TakeQueuedMessage(ctx context.Context, id domain.SessionID, key string) (*app.QueuedMessage, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	message, err := scanQueuedMessage(tx.QueryRowContext(ctx,
		`DELETE FROM message_queue WHERE session_id = ? AND id = ? AND state <> 'sending' RETURNING `+queuedMessageColumns, id, key))
	if err == nil {
		if message.Scheduled {
			if err := setQueuedRunResult(ctx, tx, id, key, "stopped", "Removed from the queue"); err != nil {
				return nil, err
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return message, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	var state app.QueueState
	err = tx.QueryRowContext(ctx, `SELECT state FROM message_queue WHERE session_id = ? AND id = ?`, id, key).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, app.ErrQueuedMessageNotFound
	}
	if err != nil {
		return nil, err
	}
	return nil, app.ErrQueuedMessageSending
}

func (r messageQueueRepo) ClaimQueuedMessage(ctx context.Context, id domain.SessionID) (*app.QueuedMessage, error) {
	message, err := scanQueuedMessage(r.db.QueryRowContext(ctx, `
		UPDATE message_queue SET state = 'sending'
		WHERE seq = (SELECT seq FROM message_queue WHERE session_id = ? ORDER BY seq LIMIT 1)
		  AND state = 'queued'
		RETURNING `+queuedMessageColumns, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return message, err
}

func (r messageQueueRepo) FinishQueuedMessage(ctx context.Context, id domain.SessionID, key string, state app.QueueState, detail string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	var scheduled bool
	err = tx.QueryRowContext(ctx, `SELECT scheduled FROM message_queue WHERE session_id = ? AND id = ? AND state = 'sending'`, id, key).Scan(&scheduled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if scheduled && state != app.QueueWaiting {
		status := "started"
		if state == app.QueueFailed {
			status = "failed"
		}
		if err := setQueuedRunResult(ctx, tx, id, key, status, detail); err != nil {
			return err
		}
		state = ""
	}
	if state == "" {
		_, err = tx.ExecContext(ctx, `DELETE FROM message_queue WHERE session_id = ? AND id = ? AND state = 'sending'`, id, key)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE message_queue SET state = ?, error = ? WHERE session_id = ? AND id = ? AND state = 'sending'`, state, detail, id, key)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func setQueuedRunResult(ctx context.Context, tx *sql.Tx, id domain.SessionID, key, status, detail string) error {
	_, err := tx.ExecContext(ctx, `UPDATE scheduled_runs SET status = ?, error = ? WHERE id = ? AND session_id = ? AND status = 'queued'`,
		status, detail, key, id)
	return err
}

func (r messageQueueRepo) RecoverQueuedMessages(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	if _, err := tx.ExecContext(ctx, `UPDATE scheduled_runs SET status='interrupted', error='Server stopped while delivering this run'
		WHERE status='queued' AND id IN (SELECT id FROM message_queue WHERE scheduled=1 AND state='sending')`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM message_queue WHERE scheduled=1 AND state='sending'`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE message_queue SET state = 'failed',
		error = 'Delivery was interrupted. Check the chat before sending again.' WHERE state = 'sending'`); err != nil {
		return err
	}
	return tx.Commit()
}

func (r messageQueueRepo) ScheduledMessageCurrent(ctx context.Context, id domain.SessionID, key, cwd string) (bool, error) {
	var valid bool
	err := r.read.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM scheduled_runs r JOIN scheduled_tasks t ON t.id = r.task_id
		WHERE r.id = ? AND r.session_id = ? AND r.status = 'queued'
		AND json_extract(t.body, '$.targetSessionId') = r.session_id AND json_extract(t.body, '$.cwd') = ?
	)`, key, id, cwd).Scan(&valid)
	return valid, err
}

func (r messageQueueRepo) CancelScheduledMessages(ctx context.Context, id domain.SessionID, reason string) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	if _, err := tx.ExecContext(ctx, `UPDATE scheduled_runs SET status='failed', error=?
		WHERE session_id=? AND status='queued' AND NOT EXISTS (SELECT 1 FROM message_queue q WHERE q.id=scheduled_runs.id AND q.state='sending')`,
		reason, id); err != nil {
		return false, err
	}
	changed, err := scheduledRowChanged(tx.ExecContext(ctx, `DELETE FROM message_queue WHERE session_id=? AND scheduled=1 AND state='queued'`, id))
	if err != nil {
		return false, err
	}
	return changed, tx.Commit()
}

func (r messageQueueRepo) QueuedSessionIDs(ctx context.Context) ([]domain.SessionID, error) {
	rows, err := r.read.QueryContext(ctx, `SELECT DISTINCT session_id FROM message_queue WHERE state = 'queued'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []domain.SessionID
	for rows.Next() {
		var id domain.SessionID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

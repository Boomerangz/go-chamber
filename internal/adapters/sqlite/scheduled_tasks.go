package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/scheduler"
)

type scheduledTaskRepo struct{ db *sql.DB }

type scheduledTaskBody struct {
	app.ScheduledTaskInput
	PermissionMode  string             `json:"permissionMode,omitempty"`
	Loop            *app.ScheduledLoop `json:"loop,omitempty"`
	ScheduleVersion int                `json:"scheduleVersion,omitempty"`
}

func (s *Store) ScheduledTasks() scheduler.ScheduledTaskRepo { return scheduledTaskRepo{s.db} }

func scanScheduledTask(row scanner) (app.ScheduledTask, error) {
	var task app.ScheduledTask
	var next string
	var body []byte
	if err := row.Scan(&task.ID, &task.Revision, &next, &body); err != nil {
		return task, err
	}
	var err error
	task.NextAt, err = parseTime(next)
	var stored scheduledTaskBody
	decodeErr := json.Unmarshal(body, &stored)
	task.ScheduledTaskInput, task.PermissionMode, task.Loop = stored.ScheduledTaskInput, stored.PermissionMode, stored.Loop
	task.ScheduleVersion = stored.ScheduleVersion
	return task, errors.Join(err, decodeErr)
}

func (r scheduledTaskRepo) ListScheduledTasks(ctx context.Context) ([]app.ScheduledTask, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id, revision, next_at, body FROM scheduled_tasks ORDER BY rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := []app.ScheduledTask{}
	for rows.Next() {
		task, err := scanScheduledTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func (r scheduledTaskRepo) GetScheduledTask(ctx context.Context, id string) (app.ScheduledTask, error) {
	task, err := scanScheduledTask(r.db.QueryRowContext(ctx, `SELECT id, revision, next_at, body FROM scheduled_tasks WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return task, app.ErrScheduledTaskMissing
	}
	return task, err
}

func (r scheduledTaskRepo) SaveScheduledTask(ctx context.Context, task app.ScheduledTask) error {
	return saveScheduledTask(ctx, r.db.ExecContext, task)
}

func saveScheduledTask(ctx context.Context, exec func(context.Context, string, ...any) (sql.Result, error), task app.ScheduledTask) error {
	body, err := json.Marshal(scheduledTaskBody{task.ScheduledTaskInput, task.PermissionMode, task.Loop, task.ScheduleVersion})
	if err != nil {
		return err
	}
	if task.Revision == 0 {
		_, err := exec(ctx, `INSERT INTO scheduled_tasks (id, revision, next_at, body) VALUES (?, 1, ?, ?)`, task.ID, formatTime(task.NextAt), body)
		return err
	}
	result, err := exec(ctx, `UPDATE scheduled_tasks SET revision=revision+1, next_at=?, body=? WHERE id=? AND revision=?`, formatTime(task.NextAt), body, task.ID, task.Revision)
	changed, err := scheduledRowChanged(result, err)
	if err == nil && !changed {
		return app.ErrScheduledTaskChanged
	}
	return err
}

func (r scheduledTaskRepo) ApplyLoopChanges(ctx context.Context, saves, removals []app.ScheduledTask) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	for _, task := range saves {
		if err := saveScheduledTask(ctx, tx.ExecContext, task); err != nil {
			return err
		}
	}
	for _, task := range removals {
		changed, err := scheduledRowChanged(tx.ExecContext(ctx, `DELETE FROM scheduled_tasks WHERE id=? AND revision=?`, task.ID, task.Revision))
		if err != nil {
			return err
		}
		if !changed {
			return app.ErrScheduledTaskChanged
		}
	}
	return tx.Commit()
}

func (r scheduledTaskRepo) DeleteScheduledTask(ctx context.Context, id string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	if _, err := tx.ExecContext(ctx, `DELETE FROM message_queue WHERE scheduled=1 AND state='queued'
		AND id IN (SELECT id FROM scheduled_runs WHERE task_id=?)`, id); err != nil {
		return err
	}
	changed, err := scheduledRowChanged(tx.ExecContext(ctx, `DELETE FROM scheduled_tasks WHERE id=?`, id))
	if err != nil {
		return err
	}
	if !changed {
		return app.ErrScheduledTaskMissing
	}
	return tx.Commit()
}

func (r scheduledTaskRepo) ClaimScheduledRun(ctx context.Context, task app.ScheduledTask, result *app.ScheduledRun, next time.Time) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	run := *result
	if !run.ScheduledFor.IsZero() {
		result, err := tx.ExecContext(ctx, `UPDATE scheduled_tasks SET revision=revision+1, next_at=? WHERE id=? AND revision=? AND next_at=?`,
			formatTime(next), task.ID, task.Revision, formatTime(run.ScheduledFor))
		if changed, err := scheduledRowChanged(result, err); !changed || err != nil {
			return false, err
		}
	} else {
		var revision int64
		err := tx.QueryRowContext(ctx, `SELECT revision FROM scheduled_tasks WHERE id=?`, task.ID).Scan(&revision)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && revision != task.Revision) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	if run.Status == "queued" {
		if err := queueScheduledRun(ctx, tx, task, &run); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO scheduled_runs (id, task_id, scheduled_for, started_at, session_id, status, error, existing_session)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, run.ID, task.ID, formatTime(run.ScheduledFor), formatTime(run.StartedAt),
		run.SessionID, run.Status, run.Error, run.ExistingSession); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	*result = run
	return true, nil
}

func queueScheduledRun(ctx context.Context, tx *sql.Tx, task app.ScheduledTask, run *app.ScheduledRun) error {
	var alreadyQueued bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM scheduled_runs r JOIN message_queue q ON q.id = r.id
		WHERE r.task_id = ? AND r.session_id = ? AND q.state IN ('queued', 'sending')
	)`, task.ID, task.TargetSessionID).Scan(&alreadyQueued); err != nil {
		return err
	}
	run.ExistingSession = true
	if alreadyQueued {
		run.Status, run.Error = "skipped", "A previous occurrence is still queued"
		return nil
	}
	var budget *int64
	if task.Goal {
		budget = &task.TokenBudget
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO message_queue (session_id, id, text, images, scheduled, goal_budget, model, effort) VALUES (?, ?, ?, '[]', 1, ?, ?, ?)`,
		task.TargetSessionID, run.ID, task.Prompt, budget, task.Model, task.Effort)
	return err
}

func scheduledRowChanged(result sql.Result, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (r scheduledTaskRepo) SaveScheduledRunResult(ctx context.Context, run app.ScheduledRun) error {
	_, err := r.db.ExecContext(ctx, `UPDATE scheduled_runs SET session_id=?, status=?, error=? WHERE id=?`, run.SessionID, run.Status, run.Error, run.ID)
	return err
}

func (r scheduledTaskRepo) ListScheduledRuns(ctx context.Context, id string) ([]app.ScheduledRun, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT r.id, r.task_id, r.scheduled_for, r.started_at, r.session_id, r.status, r.error, r.existing_session,
		COALESCE(c.status, ''), COALESCE(c.error, '') FROM scheduled_runs r LEFT JOIN scheduled_worktree_cleanup c ON c.run_id=r.id
		WHERE r.task_id=? ORDER BY r.started_at DESC, r.rowid DESC LIMIT 30`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []app.ScheduledRun{}
	for rows.Next() {
		var run app.ScheduledRun
		var occurrence, started string
		if err := rows.Scan(&run.ID, &run.TaskID, &occurrence, &started, &run.SessionID, &run.Status, &run.Error, &run.ExistingSession,
			&run.CleanupStatus, &run.CleanupError); err != nil {
			return nil, err
		}
		run.ScheduledFor, err = parseTime(occurrence)
		if err != nil {
			return nil, err
		}
		run.StartedAt, err = parseTime(started)
		if err != nil {
			return nil, err
		}
		runs = append(runs, run)
	}
	return runs, rows.Err()
}

func (r scheduledTaskRepo) SaveScheduledWorktreeCleanup(ctx context.Context, job app.ScheduledWorktreeCleanup) error {
	worktree, err := json.Marshal(job.Worktree)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO scheduled_worktree_cleanup (run_id, session_id, worktree, status, error) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(run_id) DO UPDATE SET status=excluded.status, error=excluded.error`, job.RunID, job.SessionID, worktree, job.Status, job.Error)
	return err
}

func (r scheduledTaskRepo) PendingScheduledWorktreeCleanups(ctx context.Context) ([]app.ScheduledWorktreeCleanup, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT c.run_id, c.session_id, c.worktree, c.status, COALESCE(r.status, '')
		FROM scheduled_worktree_cleanup c LEFT JOIN scheduled_runs r ON r.id=c.run_id
		WHERE c.status IN ('waiting', 'removing')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []app.ScheduledWorktreeCleanup
	for rows.Next() {
		var job app.ScheduledWorktreeCleanup
		var worktree []byte
		if err := rows.Scan(&job.RunID, &job.SessionID, &worktree, &job.Status, &job.RunStatus); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(worktree, &job.Worktree); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (r scheduledTaskRepo) InterruptScheduledDispatches(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `UPDATE scheduled_runs SET status='interrupted', error='Server stopped while starting this run'
		WHERE status='dispatching' OR (status='queued' AND NOT EXISTS (SELECT 1 FROM message_queue q WHERE q.id=scheduled_runs.id))`)
	return err
}

// Package sqlite implements persistence ports on SQLite (pure Go driver).
package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"time"

	_ "modernc.org/sqlite"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store keeps one connection for writes, which SQLite serializes anyway,
// and a read-only pool beside it: in WAL mode a long read (a full history,
// a search) then never holds up the append every published event makes.
type Store struct {
	db   *sql.DB
	read *sql.DB
}

const readers = 4

// Open opens (creating if needed) the database at path and applies pending
// migrations. Schema version is tracked in PRAGMA user_version.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db, migrations); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	read, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)")
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	read.SetMaxOpenConns(readers)
	return &Store{db: db, read: read}, nil
}

func (s *Store) Close() error { return errors.Join(s.read.Close(), s.db.Close()) }

func (s *Store) Sessions() app.SessionRepo { return sessionRepo{s.db} }

func (s *Store) Quotas() app.QuotaRepo { return quotaRepo{s.db} }

// EraseSession deletes the session with its events and search entries in
// one transaction.
func (s *Store) EraseSession(ctx context.Context, id domain.SessionID) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	for _, q := range []string{
		`DELETE FROM messages_fts WHERE rowid IN (SELECT id FROM message_keys WHERE session_id = ?)`,
		`DELETE FROM message_keys WHERE session_id = ?`,
		`DELETE FROM events WHERE session_id = ?`,
		`DELETE FROM team_tasks WHERE root_session_id = ?`,
		`DELETE FROM team_boards WHERE root_session_id = ?`,
		`DELETE FROM agent_pages WHERE session_id = ?`,
		`DELETE FROM native_session_overrides WHERE session_id = ?`,
		`DELETE FROM native_conversations WHERE id = (SELECT native_id FROM sessions WHERE id = ?)`,
		`DELETE FROM sessions WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// migrate applies migrations/*.sql from fsys that are newer than the schema
// version. Each file runs in its own transaction together with the version bump.
func migrate(db *sql.DB, fsys fs.FS) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	names, _ := fs.Glob(fsys, "migrations/*.sql")
	sort.Strings(names)
	for i := version; i < len(names); i++ {
		if err := applyMigration(db, fsys, names[i], i+1); err != nil {
			return fmt.Errorf("%s: %w", names[i], err)
		}
	}
	return nil
}

func applyMigration(db *sql.DB, fsys fs.FS, name string, version int) error {
	body, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	if _, err := tx.Exec(string(body)); err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		return err
	}
	return tx.Commit()
}

type sessionRepo struct{ db *sql.DB }

const sessionCols = "id, agent, cwd, native_id, parent_id, status, title, interruption_reason, resume_after, approval_reviewer, created_at, active_at, model, effort, permission_mode, fork_of, auto_continue, worktree, archived_at, interrupted_with_request, interrupted_request, seen_item, seen_at, ended_at, pinned, pin_revision, chat_workspace, last_turn_failed, preset_id, step_limit"

func (r sessionRepo) Save(ctx context.Context, s domain.SessionSnapshot) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO sessions (`+sessionCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET agent=excluded.agent, cwd=excluded.cwd, native_id=excluded.native_id,
		parent_id=excluded.parent_id, status=excluded.status, title=excluded.title,
		interruption_reason=excluded.interruption_reason, resume_after=excluded.resume_after,
		approval_reviewer=excluded.approval_reviewer, created_at=excluded.created_at, active_at=excluded.active_at,
		model=excluded.model, effort=excluded.effort, permission_mode=excluded.permission_mode,
		fork_of=excluded.fork_of, auto_continue=excluded.auto_continue, worktree=excluded.worktree,
		archived_at=excluded.archived_at, interrupted_with_request=excluded.interrupted_with_request, interrupted_request=excluded.interrupted_request,
		seen_item=excluded.seen_item, seen_at=excluded.seen_at, ended_at=excluded.ended_at, pinned=CASE WHEN excluded.pin_revision >= sessions.pin_revision THEN excluded.pinned ELSE sessions.pinned END,
 pin_revision=MAX(sessions.pin_revision, excluded.pin_revision), chat_workspace=excluded.chat_workspace, last_turn_failed=excluded.last_turn_failed, preset_id=excluded.preset_id, step_limit=excluded.step_limit`,
		s.ID, s.Agent, s.Cwd, s.NativeID, s.ParentID, s.Status, s.Title, s.Interruption.Reason,
		formatTime(s.Interruption.ResumeAfter), s.ApprovalReviewer, formatTime(s.CreatedAt), formatTime(s.ActiveAt), s.Model, s.Effort,
		s.PermissionMode, s.ForkOf, s.AutoContinue, encodeWorktree(s.Worktree), formatTime(s.ArchivedAt),
		s.Interruption.WithRequest, s.Interruption.Request, s.Seen.Item, formatTime(s.Seen.At), formatTime(s.EndedAt), s.Pinned, s.PinRevision, s.ChatWorkspace, s.LastTurnFailed, s.Preset, s.StepLimit)
	return err
}

// encodeWorktree stores a session's worktree as JSON; "" means none.
func encodeWorktree(wt *domain.Worktree) string {
	if wt == nil {
		return ""
	}
	blob, _ := json.Marshal(wt)
	return string(blob)
}

func (r sessionRepo) Get(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, err := scanSession(r.db.QueryRowContext(ctx, `SELECT `+sessionCols+` FROM sessions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return s, fmt.Errorf("%w: %s", app.ErrSessionNotFound, id)
	}
	return s, err
}

func (r sessionRepo) List(ctx context.Context) ([]domain.SessionSnapshot, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+sessionCols+` FROM sessions ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.SessionSnapshot{}
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

type scanner interface{ Scan(dest ...any) error }

func scanSession(row scanner) (domain.SessionSnapshot, error) {
	var s domain.SessionSnapshot
	var resume, created, active, worktree, archived, seen, ended string
	err := row.Scan(&s.ID, &s.Agent, &s.Cwd, &s.NativeID, &s.ParentID, &s.Status, &s.Title,
		&s.Interruption.Reason, &resume, &s.ApprovalReviewer, &created, &active, &s.Model, &s.Effort,
		&s.PermissionMode, &s.ForkOf, &s.AutoContinue, &worktree, &archived, &s.Interruption.WithRequest, &s.Interruption.Request,
		&s.Seen.Item, &seen, &ended, &s.Pinned, &s.PinRevision, &s.ChatWorkspace, &s.LastTurnFailed, &s.Preset, &s.StepLimit)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if worktree != "" {
		s.Worktree = &domain.Worktree{}
		if err := json.Unmarshal([]byte(worktree), s.Worktree); err != nil {
			return domain.SessionSnapshot{}, fmt.Errorf("session %s: bad worktree: %w", s.ID, err)
		}
	}
	for _, f := range []struct {
		name string
		raw  string
		dst  *time.Time
	}{
		{"resume_after", resume, &s.Interruption.ResumeAfter},
		{"created_at", created, &s.CreatedAt},
		{"active_at", active, &s.ActiveAt},
		{"archived_at", archived, &s.ArchivedAt},
		{"seen_at", seen, &s.Seen.At},
		{"ended_at", ended, &s.EndedAt},
	} {
		if *f.dst, err = parseTime(f.raw); err != nil {
			return domain.SessionSnapshot{}, fmt.Errorf("session %s: bad %s: %w", s.ID, f.name, err)
		}
	}
	return s, nil
}

// formatTime stores a zero time as "" so legacy rows and unset times match.
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, raw)
}

type quotaRepo struct{ db *sql.DB }

func (r quotaRepo) SaveQuota(ctx context.Context, q domain.QuotaSnapshot) error {
	if q.UpdatedAt.IsZero() {
		q.UpdatedAt = time.Now().UTC()
	}
	blob, err := json.Marshal(q)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO quotas (agent, snapshot, updated_at) VALUES (?,?,?)
		ON CONFLICT(agent) DO UPDATE SET snapshot=excluded.snapshot, updated_at=excluded.updated_at`,
		q.Agent, string(blob), q.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (r quotaRepo) GetQuota(ctx context.Context, agent domain.AgentKind) (domain.QuotaSnapshot, bool, error) {
	var blob string
	err := r.db.QueryRowContext(ctx, `SELECT snapshot FROM quotas WHERE agent = ?`, agent).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.QuotaSnapshot{}, false, nil
	}
	if err != nil {
		return domain.QuotaSnapshot{}, false, err
	}
	q, err := decodeQuota(blob)
	return q, err == nil, err
}

func (r quotaRepo) ListQuotas(ctx context.Context) ([]domain.QuotaSnapshot, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT snapshot FROM quotas ORDER BY agent`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.QuotaSnapshot{}
	for rows.Next() {
		var blob string
		if err := rows.Scan(&blob); err != nil {
			return nil, err
		}
		q, err := decodeQuota(blob)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

func decodeQuota(blob string) (domain.QuotaSnapshot, error) {
	var q domain.QuotaSnapshot
	if err := json.Unmarshal([]byte(blob), &q); err != nil {
		return domain.QuotaSnapshot{}, fmt.Errorf("quota snapshot: %w", err)
	}
	return q, nil
}

// reader is the pool reads go through.
func (s *Store) reader() *sql.DB { return s.read }

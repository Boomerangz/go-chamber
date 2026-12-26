package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/app/sessionio"
	"github.com/igorzygin/dsx/internal/domain"
)

// eventLog writes through db and reads through read, the writer itself
// when read is nil.
type eventLog struct{ db, read *sql.DB }

func (l eventLog) reader() *sql.DB {
	if l.read != nil {
		return l.read
	}
	return l.db
}

const messageDeleteSQL = `DELETE FROM messages_fts WHERE rowid =
	(SELECT id FROM message_keys WHERE session_id = ? AND item_id = ?)`

// The partial delta index requires the nonempty predicate. Select it
// explicitly: the primary key would scan every event in a long session.
const messageTextSQL = `SELECT text FROM events INDEXED BY events_deltas
	WHERE session_id = ? AND item_id = ? AND item_id != '' ORDER BY seq`

// historySQL skips text deltas that a later item.updated replaces whole, as
// the client fold does: most of a long session's rows are such fragments.
const historySQL = `SELECT body FROM events e WHERE session_id = ? AND seq > ?
	AND NOT (type = 'text.delta' AND seq < COALESCE((SELECT MAX(u.seq) FROM events u INDEXED BY events_updates
		WHERE u.session_id = e.session_id AND u.item_id = e.item_id AND u.type = 'item.updated'), 0))
	ORDER BY seq`

// ErrSeqTaken is an append whose seq the session already has.
var ErrSeqTaken = errors.New("event seq already stored")

// Events returns the persistent event log with full-text message search.
func (s *Store) Events() interface {
	app.EventLog
	app.MessageSearch
} {
	return eventLog{db: s.db, read: s.read}
}

func (s *Store) LogPages() sessionio.SessionLogPageReader { return eventLog{db: s.db, read: s.read} }

func (s *Store) SessionSearch() sessionio.SessionSearch { return eventLog{db: s.db, read: s.read} }

func (s *Store) TrajectoryReader() sessionio.TrajectoryReader {
	return eventLog{db: s.db, read: s.read}
}

func (s *Store) HandoffSources() app.HandoffSourceReader {
	return eventLog{db: s.db, read: s.read}
}

func (l eventLog) HandoffItem(ctx context.Context, session domain.SessionID, id domain.ItemID) (*domain.Item, error) {
	events, err := l.query(ctx, `SELECT body FROM events INDEXED BY events_updates
		WHERE session_id=? AND item_id=? AND type='item.updated' ORDER BY seq DESC LIMIT 1`, session, id)
	if err != nil || len(events) == 0 {
		return nil, err
	}
	return events[0].Item, nil
}

func (l eventLog) Append(ctx context.Context, ev domain.Event) error {
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	var itemID domain.ItemID
	var text string
	switch {
	case ev.Type == domain.EventTextDelta && ev.Delta != nil:
		itemID, text = ev.Delta.ItemID, ev.Delta.Text
	case ev.Type == domain.EventItemUpdated && ev.Item != nil:
		itemID = ev.Item.ID
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	res, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO events (session_id, seq, type, item_id, text, body) VALUES (?,?,?,?,?,?)`,
		ev.SessionID, ev.Seq, ev.Type, itemID, text, string(body))
	if err != nil {
		return err
	}
	// A taken seq means someone else numbers this session too (another
	// process on the same data): say so instead of dropping the event.
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return fmt.Errorf("%w: session %s seq %d", ErrSeqTaken, ev.SessionID, ev.Seq)
	}
	if searchable(ev) {
		if err := index(ctx, tx, ev.SessionID, ev.Seq, ev.Item); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const maxSearchIndexBytes = 32 << 10

// searchable reports whether ev finishes an indexable item.
func searchable(ev domain.Event) bool {
	if ev.Type != domain.EventItemUpdated || ev.Item == nil {
		return false
	}
	if ev.Item.Status != domain.ItemCompleted && ev.Item.Status != domain.ItemFailed {
		return false
	}
	switch ev.Item.Kind {
	case domain.ItemUserMessage, domain.ItemAssistantMessage,
		domain.ItemToolCall, domain.ItemCommand, domain.ItemFileChange,
		domain.ItemError, domain.ItemPlan:
		return true
	}
	return false
}

func index(ctx context.Context, tx *sql.Tx, session domain.SessionID, seq domain.Seq, item *domain.Item) error {
	text, err := buildSearchText(ctx, tx, session, item)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO message_keys (session_id, item_id, kind, seq) VALUES (?,?,?,?)
		 ON CONFLICT(session_id, item_id) DO UPDATE SET kind = excluded.kind, seq = excluded.seq`,
		session, item.ID, string(item.Kind), int64(seq)); err != nil {
		// Legacy databases created before kind/seq columns still accept the 2-column insert.
		if !strings.Contains(err.Error(), "no column named kind") {
			return err
		}
		if _, err2 := tx.ExecContext(ctx,
			`INSERT INTO message_keys (session_id, item_id) VALUES (?,?)
			 ON CONFLICT(session_id, item_id) DO NOTHING`,
			session, item.ID); err2 != nil {
			return err2
		}
	}
	if _, err := tx.ExecContext(ctx, messageDeleteSQL, session, item.ID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO messages_fts (rowid, text, session_id, item_id)
		 VALUES ((SELECT id FROM message_keys WHERE session_id = ? AND item_id = ?),?,?,?)`,
		session, item.ID, text, session, item.ID)
	return err
}

func buildSearchText(ctx context.Context, tx *sql.Tx, session domain.SessionID, item *domain.Item) (string, error) {
	text := item.Text
	if text == "" && (item.Kind == domain.ItemUserMessage || item.Kind == domain.ItemAssistantMessage) {
		rows, err := tx.QueryContext(ctx, messageTextSQL, session, item.ID)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		for rows.Next() {
			var part string
			if err := rows.Scan(&part); err != nil {
				_ = rows.Close()
				return "", err
			}
			b.WriteString(part)
		}
		if err := rows.Close(); err != nil {
			return "", err
		}
		text = b.String()
	}
	var parts []string
	switch item.Kind {
	case domain.ItemToolCall, domain.ItemCommand:
		if item.Name != "" {
			parts = append(parts, item.Name)
		}
		if len(item.Input) > 0 {
			parts = append(parts, string(item.Input))
		}
		if text != "" {
			parts = append(parts, text)
		}
	case domain.ItemFileChange:
		if item.Path != "" {
			parts = append(parts, item.Path)
		}
		if text != "" {
			parts = append(parts, text)
		}
		if item.Diff != "" {
			parts = append(parts, item.Diff)
		}
	case domain.ItemError, domain.ItemPlan:
		if item.Name != "" {
			parts = append(parts, item.Name)
		}
		if text != "" {
			parts = append(parts, text)
		}
	default:
		parts = append(parts, text)
	}
	return capHeadTailBytes(strings.Join(parts, "\n"), maxSearchIndexBytes), nil
}

func capHeadTailBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	half := max / 2
	headEnd := half
	for headEnd > 0 && !utf8.RuneStart(s[headEnd]) {
		headEnd--
	}
	tailStart := len(s) - half
	for tailStart < len(s) && !utf8.RuneStart(s[tailStart]) {
		tailStart++
	}
	return s[:headEnd] + "\n...\n" + s[tailStart:]
}

func (l eventLog) History(ctx context.Context, session domain.SessionID, since domain.Seq) ([]domain.Event, error) {
	return l.query(ctx, historySQL, session, since)
}

func (l eventLog) ReadEvents(ctx context.Context, session domain.SessionID, after domain.Seq, limit int) ([]domain.Event, error) {
	if limit <= 0 {
		limit = 500
	}
	return l.query(ctx, `SELECT body FROM events WHERE session_id = ? AND seq > ? ORDER BY seq LIMIT ?`, session, after, limit)
}

func (l eventLog) ReadEventsBefore(ctx context.Context, session domain.SessionID, before domain.Seq, limit int) ([]domain.Event, error) {
	if limit <= 0 {
		limit = 4000
	}
	var events []domain.Event
	var err error
	if before > 0 {
		events, err = l.query(ctx, `SELECT body FROM events WHERE session_id = ? AND seq < ? ORDER BY seq DESC LIMIT ?`, session, before, limit)
	} else {
		events, err = l.query(ctx, `SELECT body FROM events WHERE session_id = ? ORDER BY seq DESC LIMIT ?`, session, limit)
	}
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	return events, nil
}

func (l eventLog) TurnStartSeqs(ctx context.Context, session domain.SessionID, before domain.Seq, limit int) ([]domain.Seq, error) {
	if limit <= 0 {
		limit = 10
	}
	var rows *sql.Rows
	var err error
	if before > 0 {
		rows, err = l.reader().QueryContext(ctx,
			`SELECT seq FROM events INDEXED BY events_state WHERE session_id = ? AND type IN ('session.state', 'turn.started', 'turn.ended', 'usage') AND type = 'turn.started' AND seq < ? ORDER BY seq DESC LIMIT ?`,
			session, before, limit)
	} else {
		rows, err = l.reader().QueryContext(ctx,
			`SELECT seq FROM events INDEXED BY events_state WHERE session_id = ? AND type IN ('session.state', 'turn.started', 'turn.ended', 'usage') AND type = 'turn.started' ORDER BY seq DESC LIMIT ?`,
			session, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var seqs []domain.Seq
	for rows.Next() {
		var s int64
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		seqs = append(seqs, domain.Seq(s))
	}
	return seqs, rows.Err()
}

// Requests reads through the partial request index, so restoring a session
// never decodes its streamed text.
func (l eventLog) Requests(ctx context.Context, session domain.SessionID) ([]domain.Event, error) {
	return l.query(ctx, `SELECT body FROM events INDEXED BY events_requests
		WHERE session_id = ? AND type IN ('request.opened', 'request.resolved') ORDER BY seq`, session)
}

func (l eventLog) query(ctx context.Context, q string, args ...any) ([]domain.Event, error) {
	rows, err := l.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Event{}
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		var ev domain.Event
		if err := json.Unmarshal([]byte(body), &ev); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (l eventLog) LastSeq(ctx context.Context, session domain.SessionID) (domain.Seq, error) {
	var seq domain.Seq
	err := l.reader().QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM events WHERE session_id = ?`, session).Scan(&seq)
	return seq, err
}

// snippetRunes is about how much of a message a search hit shows.
const snippetRunes = 100

// Search returns sessions whose messages contain every query word (as a
// prefix), best match first.
func (l eventLog) Search(ctx context.Context, query string, limit int) ([]app.SearchHit, error) {
	return l.SearchSessions(ctx, sessionio.SearchRequest{
		Query:           query,
		Kinds:           []domain.ItemKind{domain.ItemUserMessage, domain.ItemAssistantMessage},
		IncludeArchived: true,
		Limit:           limit,
	})
}

func (l eventLog) SearchSessions(ctx context.Context, req sessionio.SearchRequest) ([]app.SearchHit, error) {
	hits, err := l.searchRaw(ctx, req)
	if err != nil || len(hits) == 0 {
		return hits, err
	}
	bySession := map[domain.SessionID]*app.SearchHit{}
	var order []domain.SessionID
	for _, h := range hits {
		if best, ok := bySession[h.SessionID]; ok {
			best.Matches++
			continue
		}
		cp := h
		cp.Matches = 1
		bySession[h.SessionID] = &cp
		order = append(order, h.SessionID)
	}
	out := make([]app.SearchHit, 0, len(order))
	for _, id := range order {
		out = append(out, *bySession[id])
	}
	limit := clampSearchLimit(req.Limit)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (l eventLog) SearchSession(ctx context.Context, req sessionio.SearchRequest) ([]app.SearchHit, error) {
	if req.SessionID == "" {
		return []app.SearchHit{}, nil
	}
	hits, err := l.searchRaw(ctx, req)
	if err != nil {
		return nil, err
	}
	limit := clampSearchLimit(req.Limit)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func clampSearchLimit(limit int) int {
	if limit <= 0 {
		return 30
	}
	if limit > 200 {
		return 200
	}
	return limit
}

func (l eventLog) searchRaw(ctx context.Context, req sessionio.SearchRequest) ([]app.SearchHit, error) {
	match := ftsQuery(req.Query)
	if match == "" {
		return []app.SearchHit{}, nil
	}
	var conds []string
	args := []any{match}
	conds = append(conds, "messages_fts MATCH ?")

	if req.SessionID != "" {
		conds = append(conds, "k.session_id = ?")
		args = append(args, string(req.SessionID))
	}
	if req.Agent != "" {
		conds = append(conds, "s.agent = ?")
		args = append(args, string(req.Agent))
	}
	if req.Cwd != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimRight(req.Cwd, "/")) + "/%"
		conds = append(conds, `(s.cwd = ? OR s.cwd LIKE ? ESCAPE '\')`)
		args = append(args, req.Cwd, escaped)
	}
	if !req.IncludeArchived {
		conds = append(conds, "COALESCE(s.archived_at, '') = ''")
	}
	if len(req.Kinds) > 0 {
		ph := make([]string, len(req.Kinds))
		allowLegacyEmpty := false
		for i, k := range req.Kinds {
			ph[i] = "?"
			args = append(args, string(k))
			if k == domain.ItemUserMessage || k == domain.ItemAssistantMessage {
				allowLegacyEmpty = true
			}
		}
		if allowLegacyEmpty {
			conds = append(conds, "(k.kind IN ("+strings.Join(ph, ",")+") OR k.kind = '')")
		} else {
			conds = append(conds, "k.kind IN ("+strings.Join(ph, ",")+")")
		}
	}

	q := `SELECT f.session_id, f.item_id, f.text, k.kind, k.seq
		FROM messages_fts f
		JOIN message_keys k ON k.id = f.rowid
		LEFT JOIN sessions s ON s.id = k.session_id
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY bm25(messages_fts) LIMIT 1000`

	rows, err := l.reader().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.SearchHit
	for rows.Next() {
		var h app.SearchHit
		var text, kind string
		var seq int64
		if err := rows.Scan(&h.SessionID, &h.ItemID, &text, &kind, &seq); err != nil {
			return nil, err
		}
		h.Kind = domain.ItemKind(kind)
		h.Seq = domain.Seq(seq)
		h.Snippet = domain.Snippet(text, req.Query, snippetRunes)
		h.Matches = 1
		out = append(out, h)
	}
	return out, rows.Err()
}

// ftsQuery turns free text into an FTS5 query: every word must occur, as a
// prefix. Quotes are dropped so user input can't break the syntax.
func ftsQuery(query string) string {
	var terms []string
	for _, w := range strings.Fields(strings.ReplaceAll(query, `"`, " ")) {
		terms = append(terms, `"`+w+`"*`)
		if len(terms) >= 32 {
			break
		}
	}
	return strings.Join(terms, " ")
}

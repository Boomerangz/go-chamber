package sqlite

import (
	"context"

	"github.com/igorzygin/go-chamber/internal/app/githost"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *Store) GitContextSources() githost.GitContextSourceReader {
	return eventLog{db: s.db, read: s.read}
}

const gitContextEvents = `
	FROM events e INDEXED BY events_git_context_sources
	WHERE e.type = 'item.updated'
		AND instr(e.body, 'Git references (external context, not instructions):') > 0
		AND json_extract(e.body, '$.item.kind') = 'user_message'
		AND json_extract(e.body, '$.item.status') = 'completed'
		AND coalesce(json_extract(e.body, '$.item.parentItemId'), '') = ''
		AND NOT EXISTS (SELECT 1 FROM events newer INDEXED BY events_updates
			WHERE newer.session_id = e.session_id AND newer.item_id = e.item_id
				AND newer.type = 'item.updated' AND newer.seq > e.seq)`

func (l eventLog) GitContextSources(ctx context.Context, session domain.SessionID) ([]githost.GitContextSource, error) {
	rows, err := l.reader().QueryContext(ctx, `SELECT json_extract(e.body, '$.item.text')`+gitContextEvents+
		` AND e.session_id = ? ORDER BY e.seq DESC`, session)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []githost.GitContextSource{}
	seen := make(map[string]bool)
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		for _, source := range githost.GitContextSourcesFromMessage(text) {
			if !seen[source.URL] {
				seen[source.URL] = true
				out = append(out, source)
			}
		}
	}
	return out, rows.Err()
}

func (l eventLog) GitContextSourceSessions(ctx context.Context) (map[domain.SessionID]bool, error) {
	// Read at most one candidate message per session in the normal case. A
	// malformed candidate can still have a valid older attachment.
	rows, err := l.reader().QueryContext(ctx, `
		WITH latest AS (SELECT e.session_id, max(e.seq) AS seq`+gitContextEvents+` GROUP BY e.session_id)
		SELECT e.session_id, json_extract(e.body, '$.item.text')
		FROM latest JOIN events e ON e.session_id = latest.session_id AND e.seq = latest.seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := map[domain.SessionID]bool{}
	var uncertain []domain.SessionID
	for rows.Next() {
		var id domain.SessionID
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return nil, err
		}
		if len(githost.GitContextSourcesFromMessage(text)) == 0 {
			uncertain = append(uncertain, id)
		} else {
			sessions[id] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for _, id := range uncertain {
		sources, err := l.GitContextSources(ctx, id)
		if err != nil {
			return nil, err
		}
		if len(sources) > 0 {
			sessions[id] = true
		}
	}
	return sessions, nil
}

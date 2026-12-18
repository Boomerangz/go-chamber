package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type agentPageRepo struct{ db *sql.DB }

func (s *Store) AgentPages() nativecore.AgentPageRepo { return agentPageRepo{s.db} }

func (r agentPageRepo) SaveAgentPage(ctx context.Context, page domain.AgentPage) error {
	var answeredAt any
	if page.AnsweredAt != nil {
		answeredAt = page.AnsweredAt.UnixNano()
	}
	waitFlag := 0
	if page.WaitForResponse {
		waitFlag = 1
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO agent_pages (
			id, session_id, turn_id, request_id, title, kind, body, schema_json,
			wait_for_response, status, response_json, created_at, answered_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		page.ID, string(page.SessionID), string(page.TurnID), string(page.RequestID),
		page.Title, string(page.Kind), page.Body, string(page.Schema),
		waitFlag, string(page.Status), string(page.Response),
		page.CreatedAt.UnixNano(), answeredAt,
	)
	return err
}

func (r agentPageRepo) GetAgentPage(ctx context.Context, id string) (domain.AgentPage, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, session_id, turn_id, request_id, title, kind, body, schema_json,
		       wait_for_response, status, response_json, created_at, answered_at
		FROM agent_pages WHERE id = ?`, id)
	return scanAgentPage(row)
}

func (r agentPageRepo) ListAgentPages(ctx context.Context, sessionID domain.SessionID) ([]domain.AgentPage, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, session_id, turn_id, request_id, title, kind, body, schema_json,
		       wait_for_response, status, response_json, created_at, answered_at
		FROM agent_pages WHERE session_id = ? ORDER BY created_at ASC, id ASC`, string(sessionID))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.AgentPage{}
	for rows.Next() {
		p, err := scanAgentPage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r agentPageRepo) UpdateAgentPage(ctx context.Context, page domain.AgentPage) error {
	var answeredAt any
	if page.AnsweredAt != nil {
		answeredAt = page.AnsweredAt.UnixNano()
	}
	res, err := r.db.ExecContext(ctx, `
		UPDATE agent_pages SET status = ?, response_json = ?, answered_at = ?
		WHERE id = ?`,
		string(page.Status), string(page.Response), answeredAt, page.ID,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nativecore.ErrAgentPageNotFound
	}
	return nil
}

type agentPageScanner interface {
	Scan(dest ...any) error
}

func scanAgentPage(s agentPageScanner) (domain.AgentPage, error) {
	var (
		p          domain.AgentPage
		sessionID  string
		turnID     string
		requestID  string
		kind       string
		schemaStr  string
		waitFlag   int
		status     string
		respStr    string
		createdNs  int64
		answeredNs sql.NullInt64
	)
	err := s.Scan(
		&p.ID, &sessionID, &turnID, &requestID, &p.Title, &kind, &p.Body, &schemaStr,
		&waitFlag, &status, &respStr, &createdNs, &answeredNs,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AgentPage{}, nativecore.ErrAgentPageNotFound
	}
	if err != nil {
		return domain.AgentPage{}, err
	}
	p.SessionID = domain.SessionID(sessionID)
	p.TurnID = domain.TurnID(turnID)
	p.RequestID = domain.RequestID(requestID)
	p.Kind = domain.AgentPageKind(kind)
	p.WaitForResponse = waitFlag != 0
	p.Status = domain.AgentPageStatus(status)
	if schemaStr != "" {
		p.Schema = json.RawMessage(schemaStr)
	}
	if respStr != "" {
		p.Response = json.RawMessage(respStr)
	}
	p.CreatedAt = time.Unix(0, createdNs).UTC()
	if answeredNs.Valid {
		t := time.Unix(0, answeredNs.Int64).UTC()
		p.AnsweredAt = &t
	}
	return p, nil
}

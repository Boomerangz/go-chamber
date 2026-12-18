package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrInvalidAgentPage = errors.New("invalid agent page")
	ErrAgentPageClosed  = errors.New("agent page is already answered")
)

const (
	MaxAgentPageTitleBytes    = 256
	MaxAgentPageBodyBytes     = 128 << 10
	MaxAgentPageSchemaBytes   = 16 << 10
	MaxAgentPageResponseBytes = 64 << 10
)

type AgentPageKind string

const (
	AgentPageHTML AgentPageKind = "html"
	AgentPageForm AgentPageKind = "form"
)

func (k AgentPageKind) Valid() bool {
	return k == AgentPageHTML || k == AgentPageForm
}

type AgentPageStatus string

const (
	AgentPageOpen      AgentPageStatus = "open"
	AgentPageSubmitted AgentPageStatus = "submitted"
	AgentPageDismissed AgentPageStatus = "dismissed"
)

func (s AgentPageStatus) Valid() bool {
	return s == AgentPageOpen || s == AgentPageSubmitted || s == AgentPageDismissed
}

type AgentPage struct {
	ID              string          `json:"id"`
	SessionID       SessionID       `json:"sessionId"`
	TurnID          TurnID          `json:"turnId"`
	RequestID       RequestID       `json:"requestId,omitempty"`
	Title           string          `json:"title"`
	Kind            AgentPageKind   `json:"kind"`
	Body            string          `json:"body"`
	Schema          json.RawMessage `json:"schema,omitempty"`
	WaitForResponse bool            `json:"waitForResponse"`
	Status          AgentPageStatus `json:"status"`
	Response        json.RawMessage `json:"response,omitempty"`
	CreatedAt       time.Time       `json:"createdAt"`
	AnsweredAt      *time.Time      `json:"answeredAt,omitempty"`
}

// NewAgentPage validates invariants and builds an open AgentPage.
func NewAgentPage(in AgentPage) (AgentPage, error) {
	in.ID = strings.TrimSpace(in.ID)
	in.Title = strings.TrimSpace(in.Title)
	if in.ID == "" {
		return AgentPage{}, fmt.Errorf("%w: id is required", ErrInvalidAgentPage)
	}
	if in.SessionID == "" {
		return AgentPage{}, fmt.Errorf("%w: sessionId is required", ErrInvalidAgentPage)
	}
	if in.Title == "" || len(in.Title) > MaxAgentPageTitleBytes || strings.ContainsRune(in.Title, 0) {
		return AgentPage{}, fmt.Errorf("%w: title must be 1..%d bytes", ErrInvalidAgentPage, MaxAgentPageTitleBytes)
	}
	if !in.Kind.Valid() {
		return AgentPage{}, fmt.Errorf("%w: kind must be html or form", ErrInvalidAgentPage)
	}
	if strings.TrimSpace(in.Body) == "" || len(in.Body) > MaxAgentPageBodyBytes || strings.ContainsRune(in.Body, 0) {
		return AgentPage{}, fmt.Errorf("%w: body must be 1..%d bytes", ErrInvalidAgentPage, MaxAgentPageBodyBytes)
	}
	if len(in.Schema) > 0 {
		if len(in.Schema) > MaxAgentPageSchemaBytes || !json.Valid(in.Schema) {
			return AgentPage{}, fmt.Errorf("%w: schema must be valid JSON up to %d bytes", ErrInvalidAgentPage, MaxAgentPageSchemaBytes)
		}
	}
	if in.CreatedAt.IsZero() {
		in.CreatedAt = time.Now().UTC()
	}
	in.Status = AgentPageOpen
	in.Response = nil
	in.AnsweredAt = nil
	return in, nil
}

// Submit records a structured JSON response for an open AgentPage.
func (p *AgentPage) Submit(response json.RawMessage, at time.Time) error {
	if p.Status != AgentPageOpen {
		return ErrAgentPageClosed
	}
	if len(response) == 0 {
		response = json.RawMessage(`{}`)
	}
	if len(response) > MaxAgentPageResponseBytes || !json.Valid(response) {
		return fmt.Errorf("%w: response must be valid JSON up to %d bytes", ErrInvalidAgentPage, MaxAgentPageResponseBytes)
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	p.Status = AgentPageSubmitted
	p.Response = append(json.RawMessage(nil), response...)
	t := at.UTC()
	p.AnsweredAt = &t
	return nil
}

// Dismiss closes an open AgentPage without a user submission.
func (p *AgentPage) Dismiss(at time.Time) error {
	if p.Status != AgentPageOpen {
		return ErrAgentPageClosed
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	p.Status = AgentPageDismissed
	p.Response = nil
	t := at.UTC()
	p.AnsweredAt = &t
	return nil
}

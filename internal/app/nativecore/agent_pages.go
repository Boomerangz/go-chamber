package nativecore

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrAgentPageNotFound = errors.New("agent page not found")

type AgentPageRepo interface {
	SaveAgentPage(ctx context.Context, page domain.AgentPage) error
	GetAgentPage(ctx context.Context, id string) (domain.AgentPage, error)
	ListAgentPages(ctx context.Context, sessionID domain.SessionID) ([]domain.AgentPage, error)
	UpdateAgentPage(ctx context.Context, page domain.AgentPage) error
}

type AgentPageResponder interface {
	RespondRequest(ctx context.Context, sessionID domain.SessionID, reqID domain.RequestID, answer app.RequestAnswer) error
}

type AgentPages struct {
	repo      AgentPageRepo
	sessions  app.SessionRepo
	responder AgentPageResponder
}

func NewAgentPages(repo AgentPageRepo, sessions app.SessionRepo, responder AgentPageResponder) *AgentPages {
	return &AgentPages{repo: repo, sessions: sessions, responder: responder}
}

func (s *AgentPages) Create(ctx context.Context, page domain.AgentPage) (domain.AgentPage, error) {
	if page.ID == "" {
		page.ID = rand.Text()
	}
	valid, err := domain.NewAgentPage(page)
	if err != nil {
		return domain.AgentPage{}, err
	}
	if err := s.repo.SaveAgentPage(ctx, valid); err != nil {
		return domain.AgentPage{}, err
	}
	return valid, nil
}

func (s *AgentPages) List(ctx context.Context, sessionID domain.SessionID) ([]domain.AgentPage, error) {
	if s.sessions != nil {
		if _, err := s.sessions.Get(ctx, sessionID); err != nil {
			return nil, err
		}
	}
	pages, err := s.repo.ListAgentPages(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if pages == nil {
		return []domain.AgentPage{}, nil
	}
	return pages, nil
}

func (s *AgentPages) Respond(ctx context.Context, sessionID domain.SessionID, pageID, action string, response json.RawMessage) (domain.AgentPage, error) {
	if s.sessions != nil {
		if _, err := s.sessions.Get(ctx, sessionID); err != nil {
			return domain.AgentPage{}, err
		}
	}
	page, err := s.repo.GetAgentPage(ctx, pageID)
	if err != nil {
		return domain.AgentPage{}, err
	}
	if page.SessionID != sessionID {
		return domain.AgentPage{}, ErrAgentPageNotFound
	}
	act := strings.ToLower(strings.TrimSpace(action))
	if act == "" {
		act = "submit"
	}
	now := time.Now().UTC()
	var answer app.RequestAnswer
	switch act {
	case "submit":
		if err := page.Submit(response, now); err != nil {
			return domain.AgentPage{}, err
		}
		answer = app.RequestAnswer{
			Allow:   true,
			Content: page.Response,
		}
	case "dismiss":
		if err := page.Dismiss(now); err != nil {
			return domain.AgentPage{}, err
		}
		answer = app.RequestAnswer{
			Allow: false,
		}
	default:
		return domain.AgentPage{}, fmt.Errorf("%w: action must be submit or dismiss", domain.ErrInvalidAgentPage)
	}
	if err := s.repo.UpdateAgentPage(ctx, page); err != nil {
		return domain.AgentPage{}, err
	}
	if page.RequestID != "" && s.responder != nil {
		// Best-effort resolve pending request; ignore if already resolved/stale.
		_ = s.responder.RespondRequest(ctx, sessionID, page.RequestID, answer)
	}
	return page, nil
}

package sessionio

import (
	"context"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type SearchRequest struct {
	Query           string
	SessionID       domain.SessionID
	Agent           domain.AgentKind
	Cwd             string
	Kinds           []domain.ItemKind
	IncludeArchived bool
	Limit           int
}

type SessionSearch interface {
	SearchSessions(ctx context.Context, req SearchRequest) ([]app.SearchHit, error)
	SearchSession(ctx context.Context, req SearchRequest) ([]app.SearchHit, error)
}

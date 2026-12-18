package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// MessageSearch finds sessions by message text.
type MessageSearch interface {
	Search(ctx context.Context, query string, limit int) ([]app.SearchHit, error)
}

const defaultSearchLimit = 30

func (s *server) searchMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 || limit > 200 {
		limit = defaultSearchLimit
	}
	kindParam := q.Get("kind")
	agentParam := q.Get("agent")
	sessionParam := q.Get("sessionId")
	archParam := q.Get("includeArchived")

	if s.cfg.SessionSearch != nil && (kindParam != "" || agentParam != "" || sessionParam != "" || archParam != "") {
		includeArchived := true
		if archParam != "" {
			includeArchived = archParam == "1" || archParam == "true"
		}
		req := sessionio.SearchRequest{
			Query:           q.Get("q"),
			SessionID:       domain.SessionID(sessionParam),
			Agent:           domain.AgentKind(agentParam),
			Kinds:           parseSearchKinds(kindParam),
			IncludeArchived: includeArchived,
			Limit:           limit,
		}
		hits, err := s.cfg.SessionSearch.SearchSessions(r.Context(), req)
		if err != nil {
			s.fail(w, err)
			return
		}
		if hits == nil {
			hits = []app.SearchHit{}
		}
		writeJSON(w, http.StatusOK, hits)
		return
	}

	hits, err := s.cfg.Search.Search(r.Context(), q.Get("q"), limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if hits == nil {
		hits = []app.SearchHit{}
	}
	writeJSON(w, http.StatusOK, hits)
}

func (s *server) searchSession(w http.ResponseWriter, r *http.Request) {
	if s.cfg.SessionSearch == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "session search not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	if s.cfg.Sessions != nil {
		if _, err := s.cfg.Sessions.GetSession(r.Context(), id); err != nil {
			s.fail(w, err)
			return
		}
	}
	q := r.URL.Query()
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 || limit > 200 {
		limit = defaultSearchLimit
	}
	hits, err := s.cfg.SessionSearch.SearchSession(r.Context(), sessionio.SearchRequest{
		Query:           q.Get("q"),
		SessionID:       id,
		Kinds:           parseSearchKinds(q.Get("kind")),
		IncludeArchived: true,
		Limit:           limit,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	if hits == nil {
		hits = []app.SearchHit{}
	}
	writeJSON(w, http.StatusOK, hits)
}

func parseSearchKinds(kind string) []domain.ItemKind {
	switch kind {
	case "", "messages":
		return []domain.ItemKind{domain.ItemUserMessage, domain.ItemAssistantMessage}
	case "tools":
		return []domain.ItemKind{domain.ItemToolCall, domain.ItemCommand, domain.ItemFileChange}
	case "all":
		return nil
	default:
		return []domain.ItemKind{domain.ItemKind(kind)}
	}
}

package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) agentPageRoutes() {
	s.mux.HandleFunc("GET /api/sessions/{id}/pages", s.listAgentPages)
	s.mux.HandleFunc("POST /api/sessions/{id}/pages/{pageId}/respond", s.respondAgentPage)
}

func (s *server) listAgentPages(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AgentPages == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "agent pages not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	pages, err := s.cfg.AgentPages.List(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"pages": pages})
}

func (s *server) respondAgentPage(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AgentPages == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "agent pages not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	pageID := r.PathValue("pageId")
	var body struct {
		Action   string          `json:"action"`
		Response json.RawMessage `json:"response"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, domain.MaxAgentPageResponseBytes+4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	page, err := s.cfg.AgentPages.Respond(r.Context(), id, pageID, body.Action, body.Response)
	if err != nil {
		switch {
		case errors.Is(err, nativecore.ErrAgentPageNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		case errors.Is(err, domain.ErrAgentPageClosed):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		case errors.Is(err, domain.ErrInvalidAgentPage):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		default:
			s.fail(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"page": page})
}

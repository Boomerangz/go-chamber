package httpapi

import (
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) referenceRoutes() {
	s.mux.HandleFunc("GET /api/sessions/{id}/complete/sessions", s.completeSessions)
}

func (s *server) completeSessions(w http.ResponseWriter, r *http.Request) {
	if s.cfg.References == nil {
		writeJSON(w, http.StatusOK, []app.SessionCandidate{})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	q := r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	cands, err := s.cfg.References.Candidates(r.Context(), id, q, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	if cands == nil {
		cands = []app.SessionCandidate{}
	}
	writeJSON(w, http.StatusOK, cands)
}

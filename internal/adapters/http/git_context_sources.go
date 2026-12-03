package httpapi

import (
	"net/http"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) sessionGitContextSources(w http.ResponseWriter, r *http.Request) {
	id := sessionID(r)
	session, err := s.cfg.Sessions.GetSession(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if session.Agent != domain.AgentNative {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "Git context sources are available for Native sessions."})
		return
	}
	sources, err := s.cfg.GitContextSources.GitContextSources(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, sources)
}

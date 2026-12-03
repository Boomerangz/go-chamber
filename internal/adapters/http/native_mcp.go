package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) nativeMCPRoutes() {
	if s.cfg.NativeMCP == nil {
		return
	}
	s.mux.HandleFunc("GET /api/native/mcp", s.listNativeMCP)
	s.mux.HandleFunc("PUT /api/native/mcp/{scope}/{name}", s.changeNativeMCP)
	s.mux.HandleFunc("DELETE /api/native/mcp/{scope}/{name}", s.changeNativeMCP)
}

func (s *server) listNativeMCP(w http.ResponseWriter, r *http.Request) {
	list, err := s.cfg.NativeMCP.List(r.Context(), domain.SessionID(r.URL.Query().Get("session")))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) changeNativeMCP(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), domain.SessionID(r.URL.Query().Get("session"))
	scope, name := r.PathValue("scope"), r.PathValue("name")
	var err error
	if r.Method == http.MethodDelete {
		err = s.cfg.NativeMCP.Delete(ctx, id, scope, name)
	} else {
		var entry app.NativeMCPEntry
		if !decode(w, r, &entry) {
			return
		}
		entry.Name, entry.Scope = name, scope
		err = s.cfg.NativeMCP.Save(ctx, id, scope, entry)
	}
	switch {
	case err == nil:
		s.listNativeMCP(w, r)
	case errors.Is(err, app.ErrNativeMCP):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

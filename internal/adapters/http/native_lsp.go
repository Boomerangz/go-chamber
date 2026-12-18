package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) nativeLSPRoutes() {
	if s.cfg.NativeLSP == nil {
		return
	}
	s.mux.HandleFunc("GET /api/native/lsp", s.listNativeLSP)
	s.mux.HandleFunc("PUT /api/native/lsp/{scope}/{name}", s.changeNativeLSP)
	s.mux.HandleFunc("DELETE /api/native/lsp/{scope}/{name}", s.changeNativeLSP)
}

func (s *server) listNativeLSP(w http.ResponseWriter, r *http.Request) {
	list, err := s.cfg.NativeLSP.List(r.Context(), domain.SessionID(r.URL.Query().Get("session")))
	if err != nil {
		s.fail(w, err)
		return
	}
	if list.Servers == nil {
		list.Servers = []nativecore.LSPServer{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *server) changeNativeLSP(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), domain.SessionID(r.URL.Query().Get("session"))
	scope, name := r.PathValue("scope"), r.PathValue("name")
	var err error
	if r.Method == http.MethodDelete {
		err = s.cfg.NativeLSP.Delete(ctx, id, scope, name)
	} else {
		var entry nativecore.LSPServer
		if !decode(w, r, &entry) {
			return
		}
		entry.Name, entry.Scope = name, scope
		err = s.cfg.NativeLSP.Save(ctx, id, scope, entry)
	}
	switch {
	case err == nil:
		s.listNativeLSP(w, r)
	case errors.Is(err, nativecore.ErrNativeLSP):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

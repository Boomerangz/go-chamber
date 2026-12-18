package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type NativeHandoffLauncher interface {
	Start(context.Context, domain.SessionID, domain.ItemID, nativecore.NativeHandoffInput) (nativecore.NativeHandoffResult, error)
}

func (s *server) nativeHandoffRoutes() {
	if s.cfg.NativeHandoffs != nil {
		s.mux.HandleFunc("POST /api/sessions/{id}/handoff/{item}", s.startNativeHandoff)
	}
}

func (s *server) startNativeHandoff(w http.ResponseWriter, r *http.Request) {
	var input nativecore.NativeHandoffInput
	if !decode(w, r, &input) {
		return
	}
	result, err := s.cfg.NativeHandoffs.Start(r.Context(), sessionID(r), domain.ItemID(r.PathValue("item")), input)
	switch {
	case err == nil:
		writeJSON(w, http.StatusCreated, result)
	case errors.Is(err, nativecore.ErrInvalidNativeHandoff):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.failWorktree(w, err)
	}
}

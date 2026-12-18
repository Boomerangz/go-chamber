package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeDelegationSessions interface {
	DelegateNative(context.Context, domain.SessionID, app.NativeDelegationInput) (domain.SessionSnapshot, error)
}

func (s *server) delegateNative(tasks nativeDelegationSessions) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input app.NativeDelegationInput
		if !decode(w, r, &input) {
			return
		}
		child, err := tasks.DelegateNative(r.Context(), sessionID(r), input)
		switch {
		case err == nil:
			writeJSON(w, http.StatusCreated, child)
		case errors.Is(err, app.ErrInvalidNativeDelegation), errors.Is(err, domain.ErrInvalidPermissionMode), errors.Is(err, domain.ErrInvalidModel):
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		case errors.Is(err, domain.ErrCLIMissing):
			writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
		default:
			s.failWorktree(w, err)
		}
	}
}

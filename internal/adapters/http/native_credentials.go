package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

func (s *server) nativeCredentialsRoutes() {
	if s.cfg.NativeCredentials == nil {
		return
	}
	s.mux.HandleFunc("GET /api/settings/native/credentials", s.getNativeCredentials)
	s.mux.HandleFunc("PUT /api/settings/native/credentials/openrouter", s.putOpenRouterCredential)
	s.mux.HandleFunc("DELETE /api/settings/native/credentials/openrouter", s.deleteOpenRouterCredential)
	s.mux.HandleFunc("POST /api/settings/native/credentials/openrouter/import", s.importOpenRouterCredential)
	s.mux.HandleFunc("DELETE /api/settings/native/credentials/codex", s.deleteCodexCredential)
}

func (s *server) getNativeCredentials(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.cfg.NativeCredentials.Status(r.Context()))
}

func (s *server) putOpenRouterCredential(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key string `json:"key"`
	}
	if !decode(w, r, &body) {
		return
	}
	state, err := s.cfg.NativeCredentials.SaveOpenRouter(r.Context(), body.Key)
	if err != nil {
		if errors.Is(err, nativecore.ErrInvalidCredential) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
			return
		}
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, state)
}

func (s *server) deleteOpenRouterCredential(w http.ResponseWriter, r *http.Request) {
	state, err := s.cfg.NativeCredentials.ClearOpenRouter(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, state)
}

func (s *server) importOpenRouterCredential(w http.ResponseWriter, r *http.Request) {
	state, err := s.cfg.NativeCredentials.ImportOpenRouter(r.Context())
	if err != nil {
		if errors.Is(err, nativecore.ErrNoLegacyCredential) {
			writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
			return
		}
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, state)
}

func (s *server) deleteCodexCredential(w http.ResponseWriter, r *http.Request) {
	state, err := s.cfg.NativeCredentials.DisconnectCodex(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, state)
}

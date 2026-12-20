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
	s.mux.HandleFunc("PUT /api/settings/native/credentials/codex/gateway", s.putCodexGateway)
	s.mux.HandleFunc("POST /api/settings/native/credentials/codex/gateway/import", s.importCodexGateway)
	s.mux.HandleFunc("DELETE /api/settings/native/credentials/codex/gateway", s.deleteCodexGateway)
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

func (s *server) putCodexGateway(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL string `json:"baseUrl"`
		Token   string `json:"token"`
	}
	if !decode(w, r, &body) {
		return
	}
	state, err := s.cfg.NativeCredentials.SaveCodexGateway(r.Context(), body.BaseURL, body.Token)
	s.writeCodexGatewayResult(w, state, err)
}

func (s *server) importCodexGateway(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL string `json:"baseUrl"`
	}
	if !decode(w, r, &body) {
		return
	}
	state, err := s.cfg.NativeCredentials.ImportCodexGateway(r.Context(), body.BaseURL)
	s.writeCodexGatewayResult(w, state, err)
}

func (s *server) deleteCodexGateway(w http.ResponseWriter, r *http.Request) {
	state, err := s.cfg.NativeCredentials.ClearCodexGateway(r.Context())
	s.writeCodexGatewayResult(w, state, err)
}

func (s *server) writeCodexGatewayResult(w http.ResponseWriter, state nativecore.NativeCredentialState, err error) {
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, state)
	case errors.Is(err, nativecore.ErrInvalidCodexGatewayURL), errors.Is(err, nativecore.ErrInvalidCodexGatewayToken):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	case errors.Is(err, nativecore.ErrCodexGatewayImportUnavailable):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

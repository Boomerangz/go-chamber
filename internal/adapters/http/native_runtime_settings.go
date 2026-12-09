package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
)

type nativeRuntimeSettingsBody struct {
	TurnStepLimit int `json:"turnStepLimit"`
}

func (s *server) nativeRuntimeSettingsRoutes() {
	if s.cfg.NativeRuntimeSettings != nil {
		s.mux.HandleFunc("GET /api/settings/native", s.getNativeRuntimeSettings)
		s.mux.HandleFunc("PUT /api/settings/native", s.setNativeRuntimeSettings)
	}
}

func (s *server) getNativeRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	limit, err := s.cfg.NativeRuntimeSettings.TurnStepLimit(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nativeRuntimeSettingsBody{TurnStepLimit: limit})
}

func (s *server) setNativeRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	var body nativeRuntimeSettingsBody
	if !decode(w, r, &body) {
		return
	}
	err := s.cfg.NativeRuntimeSettings.SetTurnStepLimit(r.Context(), body.TurnStepLimit)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, body)
	case errors.Is(err, app.ErrNativeTurnStepLimit):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

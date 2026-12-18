package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

func (s *server) nativeWebSettingsRoutes() {
	if s.cfg.NativeWebSettings != nil {
		s.mux.HandleFunc("GET /api/native/web-settings", s.getNativeWebSettings)
		s.mux.HandleFunc("PUT /api/native/web-settings", s.saveNativeWebSettings)
	}
}

func (s *server) getNativeWebSettings(w http.ResponseWriter, r *http.Request) {
	v, err := s.cfg.NativeWebSettings.Get(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *server) saveNativeWebSettings(w http.ResponseWriter, r *http.Request) {
	var body nativecore.NativeWebSettingsValue
	if !decodeStrict(w, r, &body) {
		return
	}
	saved, err := s.cfg.NativeWebSettings.Save(r.Context(), body)
	if errors.Is(err, nativecore.ErrInvalidNativeWebSettings) {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

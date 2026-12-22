package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

type nativeRuntimeSettingsBody struct {
	TurnStepLimit    int   `json:"turnStepLimit"`
	PersistentShell  *bool `json:"persistentShell,omitempty"`
	RetryMaxAttempts *int  `json:"retryMaxAttempts,omitempty"`
	GoalMaxAutoTurns *int  `json:"goalMaxAutoTurns,omitempty"`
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
	ps, err := s.cfg.NativeRuntimeSettings.PersistentShell(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	retry, err := s.cfg.NativeRuntimeSettings.RetryMaxAttempts(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	goalTurns, err := s.cfg.NativeRuntimeSettings.GoalMaxAutoTurns(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nativeRuntimeSettingsBody{
		TurnStepLimit:    limit,
		PersistentShell:  &ps,
		RetryMaxAttempts: &retry,
		GoalMaxAutoTurns: &goalTurns,
	})
}

func (s *server) setNativeRuntimeSettings(w http.ResponseWriter, r *http.Request) {
	var body nativeRuntimeSettingsBody
	if !decode(w, r, &body) {
		return
	}
	if body.TurnStepLimit != 0 {
		err := s.cfg.NativeRuntimeSettings.SetTurnStepLimit(r.Context(), body.TurnStepLimit)
		if errors.Is(err, nativecore.ErrNativeTurnStepLimit) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
	} else if body.PersistentShell == nil && body.RetryMaxAttempts == nil && body.GoalMaxAutoTurns == nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: nativecore.ErrNativeTurnStepLimit.Error()})
		return
	}
	if body.PersistentShell != nil {
		if err := s.cfg.NativeRuntimeSettings.SetPersistentShell(r.Context(), *body.PersistentShell); err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.RetryMaxAttempts != nil {
		err := s.cfg.NativeRuntimeSettings.SetRetryMaxAttempts(r.Context(), *body.RetryMaxAttempts)
		if errors.Is(err, nativecore.ErrNativeRetryMaxAttempts) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	if body.GoalMaxAutoTurns != nil {
		err := s.cfg.NativeRuntimeSettings.SetGoalMaxAutoTurns(r.Context(), *body.GoalMaxAutoTurns)
		if errors.Is(err, nativecore.ErrNativeGoalMaxAutoTurns) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
			return
		}
		if err != nil {
			s.fail(w, err)
			return
		}
	}
	s.getNativeRuntimeSettings(w, r)
}

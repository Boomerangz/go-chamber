package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) nativeModelSettingsRoutes() {
	if s.cfg.NativeModelSettings == nil {
		return
	}
	s.mux.HandleFunc("GET /api/settings/native/models", s.getNativeModelSettings)
	s.mux.HandleFunc("PUT /api/settings/native/profiles/{id}", s.putNativeModelProfile)
	s.mux.HandleFunc("DELETE /api/settings/native/profiles/{id}", s.deleteNativeModelProfile)
	s.mux.HandleFunc("PUT /api/settings/native/defaults/{scope}", s.putNativeModelDefault)
	s.mux.HandleFunc("POST /api/sessions/{id}/profile", s.applyNativeSessionProfile)
}

func (s *server) getNativeModelSettings(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.cfg.NativeModelSettings.ListProfiles(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if profiles == nil {
		profiles = []nativecore.NativeModelProfile{}
	}
	personal, err := s.cfg.NativeModelSettings.GetDefault(r.Context(), "")
	if err != nil {
		s.fail(w, err)
		return
	}
	var project *nativecore.NativeModelDefault
	var projectRoot string
	if sid := r.URL.Query().Get("session"); sid != "" && s.cfg.Sessions != nil {
		if snap, serr := s.cfg.Sessions.GetSession(r.Context(), domain.SessionID(sid)); serr == nil {
			projectRoot = s.cfg.NativeModelSettings.NormalizeProject(r.Context(), snap.Cwd)
			if projectRoot != "" {
				pd, perr := s.cfg.NativeModelSettings.GetDefault(r.Context(), projectRoot)
				if perr != nil {
					s.fail(w, perr)
					return
				}
				project = &pd
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"profiles":    profiles,
		"personal":    personal,
		"project":     project,
		"projectRoot": projectRoot,
	})
}

func (s *server) putNativeModelProfile(w http.ResponseWriter, r *http.Request) {
	var body nativecore.NativeModelProfile
	if !decode(w, r, &body) {
		return
	}
	body.ID = r.PathValue("id")
	saved, err := s.cfg.NativeModelSettings.SaveProfile(r.Context(), body)
	if err != nil {
		if errors.Is(err, nativecore.ErrInvalidModelProfile) || errors.Is(err, domain.ErrInvalidModel) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *server) deleteNativeModelProfile(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.NativeModelSettings.DeleteProfile(r.Context(), r.PathValue("id")); err != nil {
		if errors.Is(err, nativecore.ErrInvalidModelProfile) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
			return
		}
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) putNativeModelDefault(w http.ResponseWriter, r *http.Request) {
	scope := r.PathValue("scope")
	var cwd string
	if scope == "project" {
		sid := r.URL.Query().Get("session")
		if sid == "" || s.cfg.Sessions == nil {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: "session query parameter is required for project scope"})
			return
		}
		snap, err := s.cfg.Sessions.GetSession(r.Context(), domain.SessionID(sid))
		if err != nil {
			s.fail(w, err)
			return
		}
		cwd = snap.Cwd
	}
	var body nativecore.NativeModelDefault
	if !decode(w, r, &body) {
		return
	}
	saved, err := s.cfg.NativeModelSettings.SetDefault(r.Context(), scope, cwd, body)
	if err != nil {
		if errors.Is(err, nativecore.ErrInvalidModelProfile) || errors.Is(err, domain.ErrInvalidModel) {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *server) applyNativeSessionProfile(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Sessions == nil {
		writeJSON(w, http.StatusNotImplemented, errorBody{Error: "sessions not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	snap, err := s.cfg.Sessions.GetSession(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if snap.Agent != domain.AgentNative {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "model profiles apply only to Native sessions"})
		return
	}
	var body struct {
		ProfileID string `json:"profileId"`
		Model     string `json:"model"`
		Effort    string `json:"effort"`
		StepLimit *int   `json:"stepLimit"`
	}
	if !decode(w, r, &body) {
		return
	}
	model, effort := body.Model, body.Effort
	stepLimit := body.StepLimit
	if body.ProfileID != "" {
		prof, perr := s.cfg.NativeModelSettings.ProfileByID(r.Context(), body.ProfileID)
		if perr != nil {
			if errors.Is(perr, nativecore.ErrModelProfileNotFound) {
				writeJSON(w, http.StatusNotFound, errorBody{Error: perr.Error()})
				return
			}
			s.fail(w, perr)
			return
		}
		if model == "" {
			model = prof.Model
			effort = prof.Effort
		}
		if stepLimit == nil {
			sl := prof.StepLimit
			stepLimit = &sl
		}
	}
	updated, err := s.cfg.Sessions.SetModel(r.Context(), id, model, effort)
	if err != nil {
		s.fail(w, err)
		return
	}
	if stepLimit != nil {
		if setter, ok := s.cfg.Sessions.(interface {
			SetStepLimit(context.Context, domain.SessionID, int) (domain.SessionSnapshot, error)
		}); ok {
			updated, err = setter.SetStepLimit(r.Context(), id, *stepLimit)
			if err != nil {
				s.fail(w, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, updated)
}

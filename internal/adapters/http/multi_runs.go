package httpapi

import (
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/multirun"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) multiRunRoutes() {
	if s.cfg.MultiRuns == nil {
		return
	}
	s.mux.HandleFunc("GET /api/native/multi-runs", s.listMultiRuns)
	s.mux.HandleFunc("POST /api/native/multi-runs", s.startMultiRun)
	s.mux.HandleFunc("GET /api/native/sessions/{session}/comparison", s.multiRunSource)
	s.mux.HandleFunc("POST /api/native/sessions/{session}/comparison", s.askAnotherModel)
	s.mux.HandleFunc("GET /api/native/multi-runs/{id}", s.multiRun)
	s.mux.HandleFunc("POST /api/native/multi-runs/{id}/fusion", s.startFusion)
	s.mux.HandleFunc("POST /api/native/multi-runs/{id}/members", s.addMultiRunMember)
	s.mux.HandleFunc("PATCH /api/native/multi-runs/{id}/members/{session}", s.changeMultiRunMember)
	s.mux.HandleFunc("POST /api/native/multi-runs/{id}/keep", s.keepMultiRunMember)
}

func (s *server) multiRunSource(w http.ResponseWriter, r *http.Request) {
	source, err := s.cfg.MultiRuns.ComparisonSource(r.Context(), domain.SessionID(r.PathValue("session")))
	if err != nil {
		s.multiRunSourceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, source)
}

func (s *server) askAnotherModel(w http.ResponseWriter, r *http.Request) {
	var in multirun.MultiRunSourceInput
	if !decode(w, r, &in) {
		return
	}
	group, err := s.cfg.MultiRuns.AskAnotherModel(r.Context(), domain.SessionID(r.PathValue("session")), in)
	if err != nil {
		s.multiRunSourceError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, group)
}

func (s *server) multiRunSourceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrSessionNotFound), errors.Is(err, multirun.ErrMultiRunNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	case errors.Is(err, multirun.ErrInvalidMultiRun):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.failWorktree(w, err)
	}
}

func (s *server) keepMultiRunMember(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SessionID domain.SessionID `json:"sessionId"`
	}
	if !decode(w, r, &input) {
		return
	}
	s.multiRunMemberResult(w, s.cfg.MultiRuns.KeepMember(r.Context(), r.PathValue("id"), input.SessionID))
}

func (s *server) addMultiRunMember(w http.ResponseWriter, r *http.Request) {
	var input struct {
		multirun.MultiRunChoice
		Variant int `json:"variant"`
	}
	if !decode(w, r, &input) {
		return
	}
	s.multiRunMemberResult(w, s.cfg.MultiRuns.AddMember(r.Context(), r.PathValue("id"), input.Variant, input.MultiRunChoice))
}

func (s *server) changeMultiRunMember(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Action string `json:"action"`
	}
	if !decode(w, r, &input) {
		return
	}
	s.multiRunMemberResult(w, s.cfg.MultiRuns.ChangeMember(r.Context(), r.PathValue("id"), domain.SessionID(r.PathValue("session")), input.Action))
}

func (s *server) multiRunMemberResult(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, multirun.ErrMultiRunNotFound), errors.Is(err, app.ErrSessionNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	case errors.Is(err, multirun.ErrInvalidMultiRun):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) startFusion(w http.ResponseWriter, r *http.Request) {
	var input multirun.FusionInput
	if !decode(w, r, &input) {
		return
	}
	fusion, err := s.cfg.MultiRuns.Fuse(r.Context(), r.PathValue("id"), input)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, fusion)
	case errors.Is(err, multirun.ErrMultiRunNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	case errors.Is(err, multirun.ErrInvalidMultiRun):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

func (s *server) listMultiRuns(w http.ResponseWriter, r *http.Request) {
	groups, err := s.cfg.MultiRuns.List(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, groups)
}

func (s *server) startMultiRun(w http.ResponseWriter, r *http.Request) {
	var in multirun.MultiRunInput
	if !decode(w, r, &in) {
		return
	}
	group, err := s.cfg.MultiRuns.Start(r.Context(), in)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, group)
	case errors.Is(err, multirun.ErrInvalidMultiRun):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.failWorktree(w, err)
	}
}

func (s *server) multiRun(w http.ResponseWriter, r *http.Request) {
	group, err := s.cfg.MultiRuns.Detail(r.Context(), r.PathValue("id"))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, group)
	case errors.Is(err, multirun.ErrMultiRunNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

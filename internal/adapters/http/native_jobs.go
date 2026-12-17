package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeJobCanceller interface {
	CancelNativeJob(ctx context.Context, id domain.SessionID, jobID string) (domain.Job, error)
}

func (s *server) nativeJobRoutes() {
	if s.cfg.Sessions != nil {
		if _, ok := s.cfg.Sessions.(nativeJobCanceller); ok {
			s.mux.HandleFunc("POST /api/sessions/{id}/jobs/{jobId}/cancel", s.cancelNativeJob)
		}
	}
}

func (s *server) cancelNativeJob(w http.ResponseWriter, r *http.Request) {
	canceller, ok := s.cfg.Sessions.(nativeJobCanceller)
	if !ok {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "not found"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	jobID := r.PathValue("jobId")
	job, err := canceller.CancelNativeJob(r.Context(), id, jobID)
	if errors.Is(err, app.ErrJobNotFound) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

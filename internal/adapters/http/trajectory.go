package httpapi

import (
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) trajectoryRoutes() {
	s.mux.HandleFunc("GET /api/sessions/{id}/trajectory", s.getTrajectory)
}

func (s *server) getTrajectory(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Trajectory == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "trajectory not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	q := r.URL.Query()
	var before int64
	if bStr := q.Get("before"); bStr != "" {
		v, err := strconv.ParseInt(bStr, 10, 64)
		if err != nil || v < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid before cursor"})
			return
		}
		before = v
	}
	var limit int
	if lStr := q.Get("limit"); lStr != "" {
		v, err := strconv.Atoi(lStr)
		if err != nil || v <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return
		}
		limit = v
	}
	page, err := s.cfg.Trajectory.Get(r.Context(), id, domain.Seq(before), limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, page)
}

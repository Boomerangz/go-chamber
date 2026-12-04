package httpapi

import (
	"net/http"
	"slices"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func (s *server) serverMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.cfg.Monitor == nil {
		http.Error(w, "server monitoring unavailable", http.StatusServiceUnavailable)
		return
	}
	metrics, err := s.cfg.Monitor.Snapshot(r.Context())
	if err != nil {
		http.Error(w, "server metrics unavailable", http.StatusServiceUnavailable)
		return
	}
	if owner, ok := s.cfg.Sessions.(interface {
		ProcessSessions() map[int32][]domain.SessionID
	}); ok {
		links := owner.ProcessSessions()
		metrics.Processes = slices.Clone(metrics.Processes)
		for i := range metrics.Processes {
			metrics.Processes[i].SessionIDs = links[metrics.Processes[i].PID]
		}
	}
	writeJSON(w, http.StatusOK, metrics)
}

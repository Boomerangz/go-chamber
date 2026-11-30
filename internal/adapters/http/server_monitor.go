package httpapi

import "net/http"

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
	writeJSON(w, http.StatusOK, metrics)
}

package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

func (s *server) nativeUsageRoutes() {
	if s.cfg.NativeUsage != nil {
		s.mux.HandleFunc("GET /api/native/usage", s.nativeUsage)
	}
}

func (s *server) nativeUsage(w http.ResponseWriter, r *http.Request) {
	days := 30
	if value := r.URL.Query().Get("days"); value != "" {
		count, err := strconv.Atoi(value)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorBody{Error: nativecore.ErrNativeUsagePeriod.Error()})
			return
		}
		days = count
	}
	report, err := s.cfg.NativeUsage.Report(r.Context(), days)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, report)
	case errors.Is(err, nativecore.ErrNativeUsagePeriod):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
	default:
		s.fail(w, err)
	}
}

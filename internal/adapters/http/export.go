package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

func (s *server) exportRoutes() {
	s.mux.HandleFunc("GET /api/sessions/{id}/export", s.exportSession)
}

func (s *server) exportSession(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Export == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "export not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	if _, err := s.cfg.Export.Plan(r.Context(), id); err != nil {
		if errors.Is(err, app.ErrSessionNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		s.fail(w, err)
		return
	}

	format := r.URL.Query().Get("format")
	if format == "" {
		format = "zip"
	}
	if format != "zip" && format != "md" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "format must be zip or md"})
		return
	}

	safeID := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, string(id))
	if safeID == "" {
		safeID = "session"
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")

	if format == "md" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="session-`+safeID+`.md"`)
		if err := s.cfg.Export.ExportMarkdown(r.Context(), id, w); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("export markdown for session %s failed: %v", id, err)
		}
		return
	}

	includeSubagents := r.URL.Query().Get("subagents") != "0"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="session-`+safeID+`.zip"`)
	if err := s.cfg.Export.ExportZIP(r.Context(), id, includeSubagents, w); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("export zip for session %s failed: %v", id, err)
	}
}

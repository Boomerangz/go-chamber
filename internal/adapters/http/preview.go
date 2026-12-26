package httpapi

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/app/sessionio"
	"github.com/igorzygin/dsx/internal/domain"
)

func (s *server) workspaceRoutes() {
	s.mux.HandleFunc("GET /api/sessions/{id}/files", s.listWorkspaceFiles)
	s.mux.HandleFunc("GET /api/sessions/{id}/preview", s.previewWorkspaceFile)
}

func (s *server) listWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Workspace == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "workspace browser not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	q := r.URL.Query()
	rel := q.Get("path")
	hidden := q.Get("hidden") == "1" || q.Get("hidden") == "true"
	limit, _ := strconv.Atoi(q.Get("limit"))

	list, err := s.cfg.Workspace.List(r.Context(), id, rel, sessionio.WorkspaceListOptions{
		Hidden: hidden,
		Limit:  limit,
	})
	if err != nil {
		s.failWorkspace(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, list)
}

func (s *server) previewWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Workspace == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "workspace browser not configured"})
		return
	}
	id := domain.SessionID(r.PathValue("id"))
	rel := r.URL.Query().Get("path")
	as := r.URL.Query().Get("as")

	rc, size, kind, err := s.cfg.Workspace.Open(r.Context(), id, rel)
	if err != nil {
		s.failWorkspace(w, err)
		return
	}
	defer func() { _ = rc.Close() }()

	if as == "text" {
		if kind != "office" || s.cfg.Office == nil || !s.cfg.Office.SupportsText(filepath.Ext(rel)) {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "text fallback is only supported for OOXML/ODF office files"})
			return
		}
		if size > sessionio.MaxOfficeInputBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "office document exceeds 10 MiB limit"})
			return
		}
		data, rerr := io.ReadAll(io.LimitReader(rc, sessionio.MaxOfficeInputBytes+1))
		if rerr != nil {
			s.fail(w, rerr)
			return
		}
		text, err := s.cfg.Office.ExtractText(data, filepath.Ext(rel), 512<<10)
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, text)
		return
	}

	switch kind {
	case "html":
		if size > sessionio.MaxHTMLPreviewBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "HTML file exceeds 2 MiB preview limit"})
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		// Response headers are already committed; client disconnects cannot be reported.
		_, _ = io.Copy(w, io.LimitReader(rc, sessionio.MaxHTMLPreviewBytes))
	case "pdf":
		if size > sessionio.MaxPDFPreviewBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "PDF file exceeds 25 MiB preview limit"})
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		// Response headers are already committed; client disconnects cannot be reported.
		_, _ = io.Copy(w, io.LimitReader(rc, sessionio.MaxPDFPreviewBytes))
	case "office":
		if s.cfg.Office == nil || !s.cfg.Office.Available() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"code":  "office_unavailable",
				"error": "LibreOffice preview engine is unavailable",
			})
			return
		}
		if size > sessionio.MaxOfficeInputBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "office document exceeds 10 MiB limit"})
			return
		}
		data, rerr := io.ReadAll(io.LimitReader(rc, sessionio.MaxOfficeInputBytes+1))
		if rerr != nil {
			s.fail(w, rerr)
			return
		}
		pdfBytes, perr := s.cfg.Office.PDF(r.Context(), id, data, filepath.Ext(rel))
		if perr != nil {
			s.failOffice(w, perr)
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		// Response headers are already committed; client disconnects cannot be reported.
		_, _ = w.Write(pdfBytes)
	default:
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "format does not support /preview"})
	}
}

func (s *server) failOffice(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sessionio.ErrOfficeUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "office_unavailable", "error": err.Error()})
	case errors.Is(err, sessionio.ErrOfficeTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"code": "office_too_large", "error": err.Error()})
	case errors.Is(err, sessionio.ErrOfficeUnsupported):
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"code": "office_unsupported", "error": err.Error()})
	default:
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "office_failed", "error": err.Error()})
	}
}

func (s *server) failWorkspace(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sessionio.ErrWorkspaceOutside):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, sessionio.ErrWorkspaceNotFound),
		errors.Is(err, app.ErrSessionNotFound),
		errors.Is(err, domain.ErrFolderGone):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, sessionio.ErrWorkspaceNotDir),
		errors.Is(err, sessionio.ErrWorkspaceNotRegular):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case errors.Is(err, sessionio.ErrWorkspaceTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()})
	default:
		s.fail(w, err)
	}
}

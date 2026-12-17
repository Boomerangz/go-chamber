package httpapi

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/igorzygin/go-chamber/internal/adapters/office"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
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

	list, err := s.cfg.Workspace.List(r.Context(), id, rel, app.WorkspaceListOptions{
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
		if kind != "office" || !office.Supports(filepath.Ext(rel)) {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "text fallback is only supported for OOXML/ODF office files"})
			return
		}
		if size > office.MaxDocumentBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "office document exceeds 10 MiB limit"})
			return
		}
		data, rerr := io.ReadAll(io.LimitReader(rc, office.MaxDocumentBytes+1))
		if rerr != nil {
			s.fail(w, rerr)
			return
		}
		text, err := office.Extract(data, filepath.Ext(rel), 512<<10)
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
		if size > app.MaxHTMLPreviewBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "HTML file exceeds 2 MiB preview limit"})
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.Copy(w, io.LimitReader(rc, app.MaxHTMLPreviewBytes))
	case "pdf":
		if size > app.MaxPDFPreviewBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "PDF file exceeds 25 MiB preview limit"})
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", "inline")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.Copy(w, io.LimitReader(rc, app.MaxPDFPreviewBytes))
	case "office":
		if s.cfg.Office == nil || !s.cfg.Office.Available() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"code":  "office_unavailable",
				"error": "LibreOffice preview engine is unavailable",
			})
			return
		}
		if size > app.MaxOfficeInputBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "office document exceeds 10 MiB limit"})
			return
		}
		data, rerr := io.ReadAll(io.LimitReader(rc, app.MaxOfficeInputBytes+1))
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
		_, _ = w.Write(pdfBytes)
	default:
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "format does not support /preview"})
	}
}

func (s *server) failOffice(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrOfficeUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"code": "office_unavailable", "error": err.Error()})
	case errors.Is(err, app.ErrOfficeTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"code": "office_too_large", "error": err.Error()})
	case errors.Is(err, app.ErrOfficeUnsupported):
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"code": "office_unsupported", "error": err.Error()})
	default:
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"code": "office_failed", "error": err.Error()})
	}
}

func (s *server) failWorkspace(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrWorkspaceOutside):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
	case errors.Is(err, app.ErrWorkspaceNotFound),
		errors.Is(err, app.ErrSessionNotFound),
		errors.Is(err, domain.ErrFolderGone):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, app.ErrWorkspaceNotDir),
		errors.Is(err, app.ErrWorkspaceNotRegular):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case errors.Is(err, app.ErrWorkspaceTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()})
	default:
		s.fail(w, err)
	}
}

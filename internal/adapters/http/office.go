package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"

	"github.com/igorzygin/dsx/internal/adapters/fsys"
	"github.com/igorzygin/dsx/internal/adapters/office"
	"github.com/igorzygin/dsx/internal/app"
)

func (s *server) officeRoutes() {
	if s.cfg.OfficeDir == "" || s.cfg.Sessions == nil {
		return
	}
	s.mux.HandleFunc("POST /api/sessions/{id}/office", s.attachOffice)
	s.mux.HandleFunc("GET /api/sessions/{id}/office/{document}", s.downloadOffice)
	s.mux.HandleFunc("GET /api/sessions/{id}/office/{document}/text", s.previewOffice)
	s.mux.HandleFunc("GET /api/sessions/{id}/office/{document}/pdf", s.previewOfficePDF)
}

func (s *server) attachOffice(w http.ResponseWriter, r *http.Request) {
	id := sessionID(r)
	if _, err := s.cfg.Sessions.GetSession(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	name := r.URL.Query().Get("name")
	mode := r.URL.Query().Get("mode")
	if !office.Supports(name) || (mode != "text" && mode != "original") {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "a supported office document and an attachment mode are required"})
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, office.MaxDocumentBytes))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{Error: "office document exceeds 10 MiB"})
		return
	}
	if mode == "text" {
		text, err := office.Extract(data, name, app.MaxAttachedTextBytes)
		if err != nil {
			writeOfficeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"text": text})
		return
	}
	if err = office.Validate(data, name); err != nil {
		writeOfficeError(w, err)
		return
	}
	s.storeOffice(w, string(id), name, data)
}

func writeOfficeError(w http.ResponseWriter, err error) {
	status := http.StatusUnprocessableEntity
	if errors.Is(err, office.ErrTextTooLarge) {
		status = http.StatusRequestEntityTooLarge
	}
	writeJSON(w, status, errorBody{Error: err.Error()})
}

func (s *server) storeOffice(w http.ResponseWriter, session, name string, data []byte) {
	if err := os.MkdirAll(s.cfg.OfficeDir, 0700); err != nil {
		s.fail(w, err)
		return
	}
	root, err := os.OpenRoot(s.cfg.OfficeDir)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer root.Close() //nolint:errcheck // Directory handle.
	if err := root.MkdirAll(session, 0700); err != nil {
		s.fail(w, err)
		return
	}
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	id := hex.EncodeToString(nonce[:]) + app.OfficeExtension(name)
	file := filepath.Join(session, id)
	f, err := root.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		s.fail(w, err)
		return
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		s.fail(w, errors.Join(err, root.Remove(file)))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (s *server) readOffice(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	id := sessionID(r)
	file := r.PathValue("document")
	if _, err := s.cfg.Sessions.GetSession(r.Context(), id); err != nil || !app.ValidOfficeAttachmentID(file) {
		http.NotFound(w, r)
		return nil, false
	}
	data, err := fsys.ReadWorkspaceFile(r.Context(), filepath.Join(s.cfg.OfficeDir, string(id)), file, office.MaxDocumentBytes)
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	return data, true
}

func (s *server) downloadOffice(w http.ResponseWriter, r *http.Request) {
	data, ok := s.readOffice(w, r)
	if !ok {
		return
	}
	name := filepath.Base(r.URL.Query().Get("name"))
	if name == "." || !office.Supports(name) {
		name = r.PathValue("document")
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Response headers are already committed; client disconnects cannot be reported.
	_, _ = w.Write(data)
}

func (s *server) previewOffice(w http.ResponseWriter, r *http.Request) {
	data, ok := s.readOffice(w, r)
	if !ok {
		return
	}
	text, err := office.Extract(data, r.PathValue("document"), 512<<10)
	if err != nil {
		writeOfficeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, text)
}

func (s *server) previewOfficePDF(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Office == nil || !s.cfg.Office.Available() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"code":  "office_unavailable",
			"error": "LibreOffice preview engine is unavailable",
		})
		return
	}
	data, ok := s.readOffice(w, r)
	if !ok {
		return
	}
	ext := filepath.Ext(r.PathValue("document"))
	pdfBytes, err := s.cfg.Office.PDF(r.Context(), sessionID(r), data, ext)
	if err != nil {
		s.failOffice(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	// Response headers are already committed; client disconnects cannot be reported.
	_, _ = w.Write(pdfBytes)
}

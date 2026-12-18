package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const maxImageBytes = app.MaxImageBytes

// imageTypes are the pictures agents take, by sniffed type.
var imageTypes = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

var errUnknownImage = errors.New("unknown image")

func (s *server) imageRoutes() {
	if s.cfg.ImagesDir == "" || s.cfg.Sessions == nil {
		return
	}
	s.mux.HandleFunc("POST /api/sessions/{id}/images", s.uploadImage)
	if s.cfg.ReadWorkspaceAttachment != nil {
		s.mux.HandleFunc("POST /api/sessions/{id}/images/from-workspace", s.importWorkspaceImage)
	}
	s.mux.HandleFunc("GET /api/sessions/{id}/images/{image}", s.serveImage)
}

// uploadImage stores the request body, a png/jpeg/gif/webp of at most
// maxImageBytes, under the session's image folder. The type is sniffed from
// the bytes, not taken from the client.
func (s *server) uploadImage(w http.ResponseWriter, r *http.Request) {
	id := sessionID(r)
	if _, err := s.cfg.Sessions.GetSession(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImageBytes))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{Error: "image is larger than 10 MB"})
		return
	}
	s.storeImage(w, id, data)
}

func (s *server) importWorkspaceImage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Path == "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "workspace path is required"})
		return
	}
	id := sessionID(r)
	session, err := s.cfg.Sessions.GetSession(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	data, err := s.cfg.ReadWorkspaceAttachment(r.Context(), session.Cwd, body.Path, maxImageBytes)
	switch {
	case errors.Is(err, sessionio.ErrFileOutsideSession):
		writeJSON(w, http.StatusForbidden, errorBody{Error: err.Error()})
	case errors.Is(err, app.ErrFileNotFound):
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	case errors.Is(err, sessionio.ErrFileNotRegular):
		writeJSON(w, http.StatusUnprocessableEntity, errorBody{Error: err.Error()})
	case errors.Is(err, app.ErrWorkspaceFileTooLarge):
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{Error: "image is larger than 10 MB"})
	case err != nil:
		s.fail(w, err)
	default:
		s.storeImage(w, id, data)
	}
}

func (s *server) storeImage(w http.ResponseWriter, id domain.SessionID, data []byte) {
	mime := http.DetectContentType(data)
	ext, ok := imageTypes[mime]
	if !ok {
		writeJSON(w, http.StatusUnsupportedMediaType, errorBody{Error: "only png, jpeg, gif and webp images are accepted"})
		return
	}
	dir := filepath.Join(s.cfg.ImagesDir, string(id))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.fail(w, err)
		return
	}
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	name := hex.EncodeToString(buf) + ext
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": name, "mimeType": mime})
}

func (s *server) serveImage(w http.ResponseWriter, r *http.Request) {
	images, err := s.resolveImages(r, []string{r.PathValue("image")})
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", images[0].MimeType)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeFile(w, r, images[0].Path)
}

// resolveImages maps uploaded image ids of the request's session to files.
func (s *server) resolveImages(r *http.Request, ids []string) ([]app.Image, error) {
	id := sessionID(r)
	if _, err := s.cfg.Sessions.GetSession(r.Context(), id); err != nil {
		return nil, err
	}
	out := make([]app.Image, 0, len(ids))
	for _, name := range ids {
		mime := app.UploadedImageMIME(name)
		if mime == "" {
			return nil, errUnknownImage
		}
		path, err := filepath.Abs(filepath.Join(s.cfg.ImagesDir, string(id), name))
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(path); err != nil {
			return nil, errUnknownImage
		}
		out = append(out, app.Image{ID: name, Path: path, MimeType: mime})
	}
	return out, nil
}

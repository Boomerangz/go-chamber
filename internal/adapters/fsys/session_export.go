package fsys

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// ReadAttachment opens an attachment belonging to session for read-only export.
// kind must be "images" or "office"; id must be a single path segment.
func (f SessionFiles) ReadAttachment(ctx context.Context, session domain.SessionID, kind, id string) (io.ReadCloser, int64, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if kind != "images" && kind != "office" {
		return nil, 0, fmt.Errorf("invalid attachment kind %q", kind)
	}
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return nil, 0, fmt.Errorf("invalid attachment id %q", id)
	}
	sid := string(session)
	if sid == "" || sid == "." || sid == ".." || strings.ContainsAny(sid, "/\\") {
		return nil, 0, fmt.Errorf("invalid session id %q", session)
	}
	dir := filepath.Join(f.Root, kind, sid)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = root.Close() }()

	file, err := root.Open(id)
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, 0, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, 0, fmt.Errorf("attachment %q is not a regular file", id)
	}
	return file, info.Size(), nil
}

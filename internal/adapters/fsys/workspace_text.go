package fsys

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
)

func ReadWorkspaceText(ctx context.Context, cwd, path string, limit int) (string, error) {
	data, err := ReadWorkspaceFile(ctx, cwd, path, limit)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("attachment must be UTF-8 text")
	}
	return string(data), nil
}

// ReadWorkspaceFile reads an attachment relative to the current session root.
// The root enforces containment even when a symlink changes during the read.
func ReadWorkspaceFile(ctx context.Context, cwd, path string, limit int) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsLocal(path) {
		return nil, sessionio.ErrFileOutsideSession
	}
	root, err := os.OpenRoot(cwd)
	if err != nil {
		return nil, app.ErrFileNotFound
	}
	defer root.Close() //nolint:errcheck // Read-only directory handle.
	// Nonblocking open lets us reject a FIFO after opening it without waiting
	// on a writer, including when a file is replaced after the completion.
	file, err := root.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, app.ErrFileNotFound
		}
		return nil, sessionio.ErrFileOutsideSession
	}
	defer file.Close() //nolint:errcheck // Read-only file.
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, sessionio.ErrFileNotRegular
	}
	if info.Size() > int64(limit) {
		return nil, app.ErrWorkspaceFileTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, errors.New("file could not be read")
	}
	if len(data) > limit {
		return nil, app.ErrWorkspaceFileTooLarge
	}
	return data, nil
}

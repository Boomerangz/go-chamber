package fsys

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/igorzygin/go-chamber/internal/adapters/office"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
	"golang.org/x/sys/unix"
)

// CopyOfficeAttachments gives the destination independent originals using
// the same IDs, so its prompt can keep the existing attachment markers.
func (f SessionFiles) CopyOfficeAttachments(ctx context.Context, from, to domain.SessionID, ids []string) error {
	_, err := f.copyOfficeAttachments(ctx, from, to, ids, false)
	return err
}

// CopyAvailableOfficeAttachments keeps the originals that are still present
// in a historical chat and reports which files were copied.
func (f SessionFiles) CopyAvailableOfficeAttachments(ctx context.Context, from, to domain.SessionID, ids []string) ([]string, error) {
	return f.copyOfficeAttachments(ctx, from, to, ids, true)
}

func (f SessionFiles) copyOfficeAttachments(ctx context.Context, from, to domain.SessionID, ids []string, allowMissing bool) ([]string, error) {
	for _, id := range ids {
		if !app.ValidOfficeAttachmentID(id) {
			return nil, errors.New("invalid Office attachment ID")
		}
	}
	return copySessionAttachments(ctx, filepath.Join(f.Root, "office"), from, to, ids, office.MaxDocumentBytes, allowMissing)
}

// The callers validate attachment IDs before preparing either session root.
// On failure, remove only the files created by this copy.
func copySessionAttachments(ctx context.Context, dir string, from, to domain.SessionID, ids []string, limit int64, allowMissing bool) (_ []string, err error) {
	source, err := sessionDir(from)
	if err != nil {
		return nil, err
	}
	destination, err := sessionDir(to)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if allowMissing && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // Directory handle.
	src, err := root.OpenRoot(source)
	if allowMissing && errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer src.Close() //nolint:errcheck // Directory handle.
	if err := root.MkdirAll(destination, 0700); err != nil {
		return nil, err
	}
	dst, err := root.OpenRoot(destination)
	if err != nil {
		return nil, err
	}
	defer dst.Close() //nolint:errcheck // Directory handle.

	seen := make(map[string]bool, len(ids))
	var copied []string
	defer func() {
		if err != nil {
			for _, id := range copied {
				err = errors.Join(err, dst.Remove(id))
			}
		}
	}()
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		found, err := copyUploadedAttachment(src, dst, id, limit)
		if err != nil {
			return nil, err
		}
		if !found {
			if allowMissing {
				continue
			}
			return nil, fmt.Errorf("attachment %s: %w", id, os.ErrNotExist)
		}
		copied = append(copied, id)
	}
	return copied, nil
}

func copyUploadedAttachment(source, destination *os.Root, id string, limit int64) (bool, error) {
	input, err := source.OpenFile(id, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer input.Close() //nolint:errcheck // Read-only input.
	info, err := input.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return false, errors.New("invalid attachment file")
	}
	output, err := destination.OpenFile(id, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false, err
	}
	n, copyErr := io.Copy(output, io.LimitReader(input, limit+1))
	if n > limit {
		copyErr = errors.New("attachment exceeds upload limit")
	}
	if err := errors.Join(copyErr, output.Close()); err != nil {
		return false, errors.Join(err, destination.Remove(id))
	}
	return true, nil
}

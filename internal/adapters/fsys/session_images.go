package fsys

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// CopyImages gives the destination session ownership of its prompt images.
func (f SessionFiles) CopyImages(ctx context.Context, from, to domain.SessionID, ids []string) ([]app.Image, error) {
	imageDir, err := filepath.Abs(filepath.Join(f.Root, "images"))
	if err != nil {
		return nil, err
	}
	images := make([]app.Image, 0, len(ids))
	for _, id := range ids {
		mime := app.UploadedImageMIME(id)
		if mime == "" {
			return nil, errors.New("invalid image attachment ID")
		}
		images = append(images, app.Image{ID: id, Path: filepath.Join(imageDir, string(to), id), MimeType: mime})
	}
	if _, err := copySessionAttachments(ctx, imageDir, from, to, ids, app.MaxImageBytes, false); err != nil {
		return nil, err
	}
	return images, nil
}

package app

import (
	"context"
	"errors"
	"regexp"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrImagesUnsupported = errors.New("agent does not accept images")

const MaxImageBytes = 10 << 20

var uploadedImageName = regexp.MustCompile(`^[0-9a-f]{32}\.(png|jpg|gif|webp)$`)

// UploadedImageMIME accepts the opaque IDs assigned to uploaded image files.
func UploadedImageMIME(id string) string {
	parts := uploadedImageName.FindStringSubmatch(id)
	if len(parts) == 0 {
		return ""
	}
	if parts[1] == "jpg" {
		return "image/jpeg"
	}
	return "image/" + parts[1]
}

// Image is a picture the user attached to a message, stored on disk.
type Image struct {
	ID       string
	Path     string
	MimeType string
}

// ImageSender is implemented by runtimes that take images with a message.
type ImageSender interface {
	SendImages(ctx context.Context, turn domain.TurnID, text string, images []Image) error
}

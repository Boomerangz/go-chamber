package nativetools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
	"golang.org/x/sys/unix"
)

const maxImageFileBytes = 10 << 20

func (t *Tools) ExecuteImage(ctx context.Context, call domain.ModelToolCall) (string, domain.ModelImage, error) {
	if err := ctx.Err(); err != nil {
		return "", domain.ModelImage{}, err
	}
	if call.Name != "read_image" {
		text, err := t.Execute(ctx, call)
		return text, domain.ModelImage{}, err
	}
	if t.DisableReadImage {
		return "", domain.ModelImage{}, errors.New("current model does not accept image input; switch to a model that supports images")
	}
	var args struct {
		Path string `json:"path"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(call.Arguments)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&args); err != nil {
		return "", domain.ModelImage{}, fmt.Errorf("invalid tool arguments: %w", err)
	}

	rootDir := t.Cwd
	path, err := t.relative(args.Path)
	if err != nil && filepath.IsAbs(args.Path) {
		roots := t.ReadRoots
		if t.OutputDir != "" {
			roots = slices.Concat(roots, []string{t.OutputDir})
		}
		for _, dir := range roots {
			rel, e := filepath.Rel(dir, args.Path)
			if e == nil && filepath.IsLocal(rel) {
				rootDir, path, err = dir, rel, nil
				break
			}
		}
	}
	if err != nil {
		return "", domain.ModelImage{}, err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return "", domain.ModelImage{}, err
	}
	defer root.Close() //nolint:errcheck // Read-only root handle.

	f, err := root.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", domain.ModelImage{}, err
	}
	defer f.Close() //nolint:errcheck // Read-only file handle.

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", domain.ModelImage{}, errors.New("image path must be a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxImageFileBytes+1))
	if err != nil {
		return "", domain.ModelImage{}, err
	}
	if len(data) > maxImageFileBytes {
		return "", domain.ModelImage{}, fmt.Errorf("image exceeds %d MiB", maxImageFileBytes>>20)
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return "", domain.ModelImage{}, fmt.Errorf("unsupported image type %q", mime)
	}
	dataURL := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	return fmt.Sprintf("Read image %s (%s, %d bytes).", args.Path, mime, len(data)), domain.ModelImage{URL: dataURL}, nil
}

package fsys

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type ChatFolders struct{ Root string }

func (f ChatFolders) CreateChatFolder(ctx context.Context, id domain.SessionID) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name, err := sessionDir(id)
	if err != nil {
		return "", err
	}
	root, err := filepath.Abs(f.Root)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	dir := filepath.Join(root, name)
	return dir, os.Mkdir(dir, 0700)
}

func (f ChatFolders) ChatFolderKey(cwd string) domain.SessionID {
	root, err := filepath.EvalSymlinks(f.Root)
	if err != nil {
		return ""
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return ""
	}
	dir, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return ""
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return ""
	}
	name, _, _ := strings.Cut(rel, string(filepath.Separator))
	return domain.SessionID(name)
}

func (f ChatFolders) RemoveChatFolder(ctx context.Context, id domain.SessionID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name, err := sessionDir(id)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(f.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // Directory handle.
	return root.RemoveAll(name)
}

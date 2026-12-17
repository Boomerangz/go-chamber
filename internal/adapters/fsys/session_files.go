package fsys

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// SessionFiles erases what go-chamber kept on disk for a session: the
// images sent with its messages, its Office attachments, the full outputs of
// its long shell commands and the handoff transcripts it was forked with. It implements app.SessionEraser.
type SessionFiles struct{ Root string }

func (f SessionFiles) EraseSession(ctx context.Context, id domain.SessionID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name, err := sessionDir(id)
	if err != nil {
		return err
	}
	return errors.Join(
		os.RemoveAll(filepath.Join(f.Root, "images", name)),
		os.RemoveAll(filepath.Join(f.Root, "office", name)),
		os.RemoveAll(filepath.Join(f.Root, "office-cache", name)),
		os.RemoveAll(filepath.Join(f.Root, "outputs", name)),
		os.RemoveAll(filepath.Join(f.Root, "transcripts", name)),
	)
}

// sessionDir is the name of a session's own folder, refusing an id that
// would reach outside its parent.
func sessionDir(id domain.SessionID) (string, error) {
	name := string(id)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "", fmt.Errorf("session id %q is not a folder name", id)
	}
	return name, nil
}

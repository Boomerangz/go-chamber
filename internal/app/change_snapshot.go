package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	maxChangeSnapshotFiles = 64
	maxChangeSnapshotBytes = 96 << 10
)

var (
	errEmptyChangeSnapshot = errors.New("there are no changes in this scope")
	errLargeChangeSnapshot = errors.New("the diff is too large to include in full")
)

type changeSnapshotFile struct {
	Path string `json:"path"`
	Diff string `json:"diff"`
}

type changeSnapshot struct {
	files    []changeSnapshotFile
	input    json.RawMessage
	location *ChangeLocation
	root     string
}

func (w *Worktrees) changeSnapshot(ctx context.Context, id domain.SessionID, scope ChangeScope) (changeSnapshot, error) {
	changes, err := w.ChangesInScope(ctx, id, scope)
	if err != nil {
		return changeSnapshot{}, err
	}
	if len(changes.Files) == 0 {
		return changeSnapshot{root: changes.Root, location: changes.Location}, errEmptyChangeSnapshot
	}
	if len(changes.Files) > maxChangeSnapshotFiles {
		return changeSnapshot{}, errLargeChangeSnapshot
	}
	files := make([]changeSnapshotFile, 0, len(changes.Files))
	size := 0
	for _, change := range changes.Files {
		diff, err := w.FileDiffInScope(ctx, id, change.Path, scope)
		if err != nil {
			return changeSnapshot{}, err
		}
		if diff == "" {
			return changeSnapshot{}, fmt.Errorf("changes moved while reading %s; refresh and try again", change.Path)
		}
		if strings.HasPrefix(diff, "\\ diff truncated:") || strings.Contains(diff, "\n\\ diff truncated:") {
			return changeSnapshot{}, errLargeChangeSnapshot
		}
		size += len(diff)
		if size > maxChangeSnapshotBytes {
			return changeSnapshot{}, errLargeChangeSnapshot
		}
		files = append(files, changeSnapshotFile{Path: change.Path, Diff: diff})
	}
	input, err := json.Marshal(files)
	if len(input) > maxChangeSnapshotBytes {
		return changeSnapshot{}, errLargeChangeSnapshot
	}
	return changeSnapshot{files: files, input: input, location: changes.Location, root: changes.Root}, err
}

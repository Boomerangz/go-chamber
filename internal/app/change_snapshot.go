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
	MaxChangeSnapshotFiles = 64
	MaxChangeSnapshotBytes = 96 << 10
)

var (
	ErrEmptyChangeSnapshot = errors.New("there are no changes in this scope")
	ErrLargeChangeSnapshot = errors.New("the diff is too large to include in full")
)

type ChangeSnapshotFile struct {
	Path string `json:"path"`
	Diff string `json:"diff"`
}

type ChangeSnapshot struct {
	Files    []ChangeSnapshotFile
	Input    json.RawMessage
	Location *ChangeLocation
	Root     string
}

func (w *Worktrees) ChangeSnapshot(ctx context.Context, id domain.SessionID, scope ChangeScope) (ChangeSnapshot, error) {
	changes, err := w.ChangesInScope(ctx, id, scope)
	if err != nil {
		return ChangeSnapshot{}, err
	}
	if len(changes.Files) == 0 {
		return ChangeSnapshot{Root: changes.Root, Location: changes.Location}, ErrEmptyChangeSnapshot
	}
	if len(changes.Files) > MaxChangeSnapshotFiles {
		return ChangeSnapshot{}, ErrLargeChangeSnapshot
	}
	files := make([]ChangeSnapshotFile, 0, len(changes.Files))
	size := 0
	for _, change := range changes.Files {
		diff, err := w.FileDiffInScope(ctx, id, change.Path, scope)
		if err != nil {
			return ChangeSnapshot{}, err
		}
		if diff == "" {
			return ChangeSnapshot{}, fmt.Errorf("changes moved while reading %s; refresh and try again", change.Path)
		}
		if strings.HasPrefix(diff, "\\ diff truncated:") || strings.Contains(diff, "\n\\ diff truncated:") {
			return ChangeSnapshot{}, ErrLargeChangeSnapshot
		}
		size += len(diff)
		if size > MaxChangeSnapshotBytes {
			return ChangeSnapshot{}, ErrLargeChangeSnapshot
		}
		files = append(files, ChangeSnapshotFile{Path: change.Path, Diff: diff})
	}
	input, err := json.Marshal(files)
	if len(input) > MaxChangeSnapshotBytes {
		return ChangeSnapshot{}, ErrLargeChangeSnapshot
	}
	return ChangeSnapshot{Files: files, Input: input, Location: changes.Location, Root: changes.Root}, err
}

func (preview PullRequestPreview) ChangeSnapshot() (ChangeSnapshot, error) {
	snapshot := ChangeSnapshot{Root: preview.Root, Location: &ChangeLocation{Branch: preview.HeadBranch, Commit: preview.Head}}
	if len(preview.Files) == 0 {
		return snapshot, ErrEmptyChangeSnapshot
	}
	snapshot.Files = make([]ChangeSnapshotFile, 0, len(preview.Files))
	for _, file := range preview.Files {
		snapshot.Files = append(snapshot.Files, ChangeSnapshotFile(file))
	}
	encoded, err := json.Marshal(snapshot.Files)
	snapshot.Input = encoded
	return snapshot, err
}

package githost

import (
	"context"
	"fmt"
	"strings"
)

type GitBoardLabel struct {
	Name        string `json:"name"`
	Color       string `json:"color,omitempty"`
	Description string `json:"description,omitempty"`
	Archived    bool   `json:"archived,omitempty"`
}

func validBoardLabelName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 1024 && !strings.ContainsAny(name, "\n\r\x00")
}

func (b *GitBoard) Labels(ctx context.Context, dir string, repo HostedRepository) ([]GitBoardLabel, error) {
	root, target, err := b.target(ctx, dir, repo)
	if err != nil {
		return nil, err
	}
	return b.host.ListGitBoardLabels(ctx, root, target)
}

func (b *GitBoard) ChangeLabels(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, change GitBoardSelectionChange) (GitBoardSelectionResult, error) {
	if !validBoardKind(kind) || number < 1 {
		return GitBoardSelectionResult{}, ErrInvalidGitBoard
	}
	if err := validateBoardSelection(change, func(name string) string {
		if !validBoardLabelName(name) {
			return ""
		}
		return name
	}); err != nil {
		return GitBoardSelectionResult{}, fmt.Errorf("%w: select each label at most once", err)
	}
	root, target, err := b.target(ctx, dir, repo)
	if err != nil {
		return GitBoardSelectionResult{}, err
	}
	return b.host.ChangeGitBoardLabels(ctx, root, target, kind, number, change)
}

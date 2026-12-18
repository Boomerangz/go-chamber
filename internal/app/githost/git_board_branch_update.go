package githost

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var ErrGitBoardBranchUpdateBlocked = errors.New("source branch update blocked")

type GitBoardBranchUpdate struct {
	Method     string `json:"method"`
	Head       string `json:"head"`
	BaseBranch string `json:"baseBranch"`
}

func (b *GitBoard) UpdateBranch(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, input GitBoardBranchUpdate) error {
	input.Head = strings.ToLower(input.Head)
	if kind != GitBoardPullRequests || number < 1 || !validCheckoutCommit(input.Head) || !validBoardBranch(input.BaseBranch) {
		return fmt.Errorf("%w: load the current pull request preview before updating the branch", ErrInvalidGitBoard)
	}
	root, target, err := b.target(ctx, dir, repo)
	if err != nil {
		return err
	}
	if input.Method != "rebase" && (input.Method != "update" || target.Host != "github.com") {
		return fmt.Errorf("%w: choose a branch update supported by this host", ErrInvalidGitBoard)
	}
	return b.host.UpdateGitBoardBranch(ctx, root, target, number, input)
}

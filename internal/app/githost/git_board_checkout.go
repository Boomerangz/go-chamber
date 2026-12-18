package githost

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type PullRequestCheckoutTarget struct {
	Repository HostedRepository
	Number     int64
	Head       string
}

func (r HostedRepository) MatchesRemote(value string) bool {
	host, path := remoteHostAndPath(value)
	return host == r.Host && strings.EqualFold(path, r.Repository)
}

type PullRequestCheckoutInput struct {
	Repository     HostedRepository `json:"repository"`
	Number         int64            `json:"-"`
	Head           string           `json:"head"`
	Branch         string           `json:"branch"`
	Model          string           `json:"model"`
	Effort         string           `json:"effort"`
	PermissionMode string           `json:"permissionMode"`
}

type PullRequestWorktreeGit interface {
	AddPullRequestWorktree(context.Context, string, string, string, PullRequestCheckoutTarget) (domain.Worktree, error)
}

type gitBoardCheckout struct {
	worktrees *app.Worktrees
	git       PullRequestWorktreeGit
	sessions  *app.Manager
}

func (b *GitBoard) WithCheckout(worktrees *app.Worktrees, git PullRequestWorktreeGit, sessions *app.Manager) *GitBoard {
	b.checkout = &gitBoardCheckout{worktrees: worktrees, git: git, sessions: sessions}
	return b
}

func (b *GitBoard) Checkout(ctx context.Context, dir string, input PullRequestCheckoutInput) (snapshot domain.SessionSnapshot, err error) {
	if b.checkout == nil {
		return snapshot, fmt.Errorf("%w: pull request worktrees are unavailable", ErrInvalidGitBoard)
	}
	if !validCheckoutCommit(input.Head) || input.Number < 1 {
		return snapshot, fmt.Errorf("%w: load the pull request preview before checking it out", ErrInvalidGitBoard)
	}
	root, repo, err := b.target(ctx, dir, input.Repository)
	if err != nil {
		return snapshot, err
	}
	current, err := b.host.ReadGitBoardItem(ctx, root, repo, GitBoardPullRequests, input.Number)
	if err != nil {
		return snapshot, err
	}
	if current.Item.Head != input.Head {
		return snapshot, app.ErrPullRequestChanged
	}
	checkout := b.checkout
	input.Branch = strings.TrimSpace(input.Branch)
	if input.Branch == "" {
		prefix := "pr"
		if repo.Host == "gitlab.com" {
			prefix = "mr"
		}
		input.Branch = fmt.Sprintf("%s-%d", prefix, input.Number)
	}
	target := PullRequestCheckoutTarget{Repository: repo, Number: input.Number, Head: input.Head}
	wt, err := checkout.worktrees.AddCustom(ctx, root, input.Branch, func(ctx context.Context, repo, path, branch string) (domain.Worktree, error) {
		return checkout.git.AddPullRequestWorktree(ctx, repo, path, branch, target)
	})
	if err != nil {
		return snapshot, err
	}
	defer func() {
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
			defer cancel()
			err = errors.Join(err, checkout.worktrees.Discard(cleanup, wt, true))
		}
	}()
	session, err := domain.NewSession(checkout.sessions.NewSessionID(), domain.AgentNative, wt.Path)
	if err != nil {
		return snapshot, err
	}
	session.Rename(app.ClipTitle(current.Item.Title))
	if err := errors.Join(session.SetWorktree(&wt), session.SetModel(input.Model, input.Effort), session.SetPermissionMode(input.PermissionMode)); err != nil {
		return snapshot, err
	}
	return checkout.sessions.RegisterSession(ctx, session)
}

func validCheckoutCommit(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && value == strings.ToLower(value)
}

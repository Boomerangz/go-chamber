package git

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/githost"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (r Repo) AddPullRequestWorktree(ctx context.Context, repo, path, branch string, target githost.PullRequestCheckoutTarget) (domain.Worktree, error) {
	ref, err := pullRequestRef(target)
	if err != nil {
		return domain.Worktree{}, err
	}
	remote, err := findCheckoutRemote(ctx, repo, target.Repository)
	if err != nil {
		return domain.Worktree{}, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return domain.Worktree{}, err
	}
	staged := "refs/go-chamber/pr-checkout/" + hex.EncodeToString(nonce[:])
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_, _ = run(cleanup, repo, "update-ref", "-d", staged)
	}()

	fetchCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	_, over, err := runCappedEnv(fetchCtx, repo, outputLimit, env, "-c", "protocol.ext.allow=never", "fetch", "--no-tags", "--no-prune", "--no-prune-tags",
		"--no-write-fetch-head", "--no-recurse-submodules", "--no-auto-maintenance", "--refmap=", "--", remote, ref+":"+staged)
	if err != nil || over {
		// Remote error output may contain credentials from the local configuration.
		if err := fetchCtx.Err(); err != nil {
			return domain.Worktree{}, fmt.Errorf("%w: fetching the pull request was interrupted: %w", app.ErrPullRequestUnavailable, err)
		}
		return domain.Worktree{}, fmt.Errorf("%w: Git could not fetch the pull request from the configured remote. Check Git access and whether the host still has its head ref", app.ErrPullRequestUnavailable)
	}
	resolved, err := run(ctx, repo, "rev-parse", "--verify", staged+"^{commit}")
	if err != nil {
		return domain.Worktree{}, err
	}
	if strings.TrimSpace(resolved) != target.Head {
		return domain.Worktree{}, app.ErrPullRequestChanged
	}
	if err := ctx.Err(); err != nil {
		return domain.Worktree{}, err
	}
	// Let Git finish the checkout so a closed browser cannot leave half of a worktree.
	return r.AddWorktreeAt(context.WithoutCancel(ctx), repo, path, branch, target.Head)
}

func pullRequestRef(target githost.PullRequestCheckoutTarget) (string, error) {
	if target.Number < 1 || (len(target.Head) != 40 && len(target.Head) != 64) {
		return "", githost.ErrInvalidGitBoard
	}
	if _, err := hex.DecodeString(target.Head); err != nil {
		return "", githost.ErrInvalidGitBoard
	}
	number := strconv.FormatInt(target.Number, 10)
	switch target.Repository.Host {
	case "github.com":
		return "refs/pull/" + number + "/head", nil
	case "gitlab.com":
		return "refs/merge-requests/" + number + "/head", nil
	default:
		return "", githost.ErrInvalidGitBoard
	}
}

func findCheckoutRemote(ctx context.Context, repo string, target githost.HostedRepository) (string, error) {
	remotes, err := configuredRemotes(ctx, repo)
	if err != nil {
		return "", fmt.Errorf("%w: could not read the configured Git remotes", app.ErrPullRequestUnavailable)
	}
	seen := make(map[string]bool)
	for _, remote := range remotes {
		// Fetch uses the first URL configured for a remote name.
		if !seen[remote.name] && target.MatchesRemote(remote.url) {
			return remote.name, nil
		}
		seen[remote.name] = true
	}
	return "", fmt.Errorf("%w: the selected repository is no longer a fetch remote", githost.ErrInvalidGitBoard)
}

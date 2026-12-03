package githost

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
)

// CLI uses the credentials already configured for gh and glab.
type CLI struct {
	read          func(context.Context, string, string, string, string, ...string) (string, error)
	write         func(context.Context, string, string, string, string, []byte) (int, string, error)
	activityWrite func(context.Context, string, string, string, string, string, []byte) (int, string, error)
}

func (c CLI) ReadPullRequest(ctx context.Context, dir string, ref app.PullRequestRef) (app.PullRequestMetadata, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cli, endpoint := pullRequestEndpoint(ref)
	if cli == "" {
		return app.PullRequestMetadata{}, "", app.ErrInvalidPullRequest
	}
	read := c.read
	if read == nil {
		read = readAPI
	}
	load := func(endpoint string, extra ...string) (string, error) {
		return read(ctx, dir, cli, ref.Host, endpoint, extra...)
	}
	metadata := func() (app.PullRequestMetadata, error) {
		data, err := load(endpoint)
		if err != nil {
			return app.PullRequestMetadata{}, err
		}
		return decodeMetadata(ref.Host, data)
	}
	before, err := metadata()
	if err != nil {
		return app.PullRequestMetadata{}, "", err
	}
	if before.ChangedFiles > app.MaxPullRequestFiles {
		return app.PullRequestMetadata{}, "", fmt.Errorf("%w: the pull request has too many changed files to include in full", app.ErrInvalidPullRequest)
	}
	var patch string
	if cli == "gh" {
		patch, err = load(endpoint, "-H", "Accept: application/vnd.github.diff")
	} else {
		patch, err = loadGitLabDiff(endpoint, before.ChangedFiles, load)
	}
	if err != nil {
		return app.PullRequestMetadata{}, "", err
	}
	after, err := metadata()
	if err != nil {
		return app.PullRequestMetadata{}, "", err
	}
	if before.Base != after.Base || before.Head != after.Head || before.ChangedFiles != after.ChangedFiles {
		return app.PullRequestMetadata{}, "", app.ErrPullRequestChanged
	}
	return after, patch, nil
}

func pullRequestEndpoint(ref app.PullRequestRef) (cli, endpoint string) {
	number := strconv.FormatInt(ref.Number, 10)
	switch ref.Host {
	case "github.com":
		return "gh", "repos/" + ref.Repository + "/pulls/" + number
	case "gitlab.com":
		return "glab", "projects/" + url.PathEscape(ref.Repository) + "/merge_requests/" + number
	default:
		return "", ""
	}
}

func decodeMetadata(host, raw string) (app.PullRequestMetadata, error) {
	invalid := fmt.Errorf("%w: the host did not return complete commit details", app.ErrPullRequestUnavailable)
	var result app.PullRequestMetadata
	var input struct {
		Title        string `json:"title"`
		State        string `json:"state"`
		ChangedFiles *int   `json:"changed_files"`
		Base, Head   struct {
			Commit string `json:"sha"`
			Branch string `json:"ref"`
		}
		ChangesCount string `json:"changes_count"`
		SourceBranch string `json:"source_branch"`
		TargetBranch string `json:"target_branch"`
		DiffRefs     struct {
			Base string `json:"base_sha"`
			Head string `json:"head_sha"`
		} `json:"diff_refs"`
	}
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		return result, invalid
	}
	result.Title, result.State = input.Title, input.State
	if host == "github.com" {
		if input.ChangedFiles == nil || *input.ChangedFiles < 0 {
			return result, invalid
		}
		result.Base, result.Head = input.Base.Commit, input.Head.Commit
		result.BaseBranch, result.HeadBranch, result.ChangedFiles = input.Base.Branch, input.Head.Branch, *input.ChangedFiles
	} else {
		if strings.HasSuffix(input.ChangesCount, "+") {
			return result, fmt.Errorf("%w: GitLab limited the number of changed files", app.ErrInvalidPullRequest)
		}
		count, err := strconv.Atoi(input.ChangesCount)
		if err != nil || count < 0 {
			return result, invalid
		}
		result.Base, result.Head = input.DiffRefs.Base, input.DiffRefs.Head
		result.BaseBranch, result.HeadBranch, result.ChangedFiles = input.TargetBranch, input.SourceBranch, count
	}
	if !isCommit(result.Base) || !isCommit(result.Head) {
		return result, invalid
	}
	return result, nil
}

func isCommit(sha string) bool {
	if len(sha) != 40 && len(sha) != 64 {
		return false
	}
	_, err := hex.DecodeString(sha)
	return err == nil
}

func loadGitLabDiff(endpoint string, changedFiles int, load func(string, ...string) (string, error)) (string, error) {
	list, err := load(endpoint + "/diffs?per_page=" + strconv.Itoa(app.MaxPullRequestFiles+1))
	if err != nil {
		return "", err
	}
	var diffs []struct {
		Collapsed bool `json:"collapsed"`
		TooLarge  bool `json:"too_large"`
	}
	if err := json.Unmarshal([]byte(list), &diffs); err != nil || len(diffs) != changedFiles {
		return "", fmt.Errorf("%w: GitLab did not list all changed files", app.ErrPullRequestUnavailable)
	}
	for _, diff := range diffs {
		if diff.Collapsed || diff.TooLarge {
			return "", fmt.Errorf("%w: GitLab did not provide every file diff", app.ErrPullRequestUnavailable)
		}
	}
	return load(endpoint + "/raw_diffs")
}

func readAPI(ctx context.Context, dir, cli, host, endpoint string, extra ...string) (string, error) {
	cmd := apiCommand(ctx, dir, cli, host, "GET", endpoint, extra...)
	out := &limitedResponse{}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", fmt.Errorf("%w: install %s and sign in to %s", app.ErrPullRequestUnavailable, cli, host)
		}
		if out.over {
			return "", fmt.Errorf("%w: the Git host response is too large to include in full", app.ErrInvalidPullRequest)
		}
		return "", fmt.Errorf("%w: %s could not read this change. Check sign-in and access to the repository", app.ErrPullRequestUnavailable, cli)
	}
	return out.buf.String(), nil
}

func apiCommand(ctx context.Context, dir, cli, host, method, endpoint string, extra ...string) *exec.Cmd {
	args := append([]string{"api", "--hostname", host, "--method", method}, extra...)
	cmd := exec.CommandContext(ctx, cli, append(args, endpoint)...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GH_PROMPT_DISABLED=1", "GIT_TERMINAL_PROMPT=0", "GLAB_NO_PROMPT=true")
	return cmd
}

type limitedResponse struct {
	buf  bytes.Buffer
	over bool
}

func (w *limitedResponse) Write(data []byte) (int, error) {
	if w.buf.Len()+len(data) > 1<<20 {
		w.over = true
		return 0, errors.New("git host response exceeds 1 MiB")
	}
	return w.buf.Write(data)
}

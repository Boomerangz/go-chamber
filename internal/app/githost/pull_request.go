package githost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type PullRequestGit interface {
	Toplevel(context.Context, string) (string, error)
	RemoteURLs(context.Context, string) ([]string, error)
	ParsePullRequestPatch(context.Context, string, string) ([]app.PullRequestFile, error)
}

type PullRequestReader interface {
	ReadPullRequest(context.Context, string, app.PullRequestRef) (app.PullRequestMetadata, string, error)
}

type PullRequests struct {
	sessions *app.Manager
	git      PullRequestGit
	hosts    PullRequestReader
}

func NewPullRequests(sessions *app.Manager, git PullRequestGit, hosts PullRequestReader) *PullRequests {
	return &PullRequests{sessions: sessions, git: git, hosts: hosts}
}

func remoteHostAndPath(raw string) (string, string) {
	var host, project string
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.RawQuery != "" || u.Fragment != "" || !slices.Contains([]string{"https", "http", "ssh", "git"}, u.Scheme) {
			return "", ""
		}
		host, project = u.Hostname(), u.Path
	} else {
		address, remotePath, ok := strings.Cut(raw, ":")
		if !ok {
			return "", ""
		}
		if _, h, ok := strings.Cut(address, "@"); ok {
			address = h
		}
		host, project = address, remotePath
	}
	return strings.ToLower(host), strings.TrimSuffix(strings.Trim(project, "/"), ".git")
}

func matchesPullRequestRemote(raw string, ref app.PullRequestRef) bool {
	host, project := remoteHostAndPath(raw)
	return strings.EqualFold(host, ref.Host) && strings.EqualFold(project, ref.Repository)
}

func (p *PullRequests) target(ctx context.Context, id domain.SessionID, rawURL string) (app.PullRequestRef, string, error) {
	ref, err := app.ParsePullRequestURL(rawURL)
	if err != nil {
		return app.PullRequestRef{}, "", err
	}
	session, err := p.sessions.GetSession(ctx, id)
	if err != nil {
		return app.PullRequestRef{}, "", err
	}
	if session.Agent != domain.AgentNative || !session.ArchivedAt.IsZero() || (session.Worktree != nil && session.Worktree.Removed) {
		return app.PullRequestRef{}, "", fmt.Errorf("%w: choose an active Native session in the pull request's repository", app.ErrInvalidPullRequest)
	}
	root, err := p.git.Toplevel(ctx, session.Cwd)
	nested, canDiscover := p.git.(nestedGitCheckouts)
	if err != nil && (!canDiscover || !errors.Is(err, app.ErrNotRepository)) {
		return app.PullRequestRef{}, "", err
	}
	if err == nil {
		remotes, err := p.git.RemoteURLs(ctx, root)
		if err != nil {
			return app.PullRequestRef{}, "", fmt.Errorf("%w: could not read the current repository's Git remotes", app.ErrPullRequestUnavailable)
		}
		if slices.ContainsFunc(remotes, func(remote string) bool { return matchesPullRequestRemote(remote, ref) }) {
			return ref, root, nil
		}
	} else {
		root = session.Cwd
	}
	if canDiscover {
		paths, err := nested.GitCheckouts(ctx, root)
		if err != nil {
			return app.PullRequestRef{}, "", fmt.Errorf("%w: could not read Git checkouts in the current project", app.ErrPullRequestUnavailable)
		}
		for _, path := range paths {
			workingDir, err := nested.GitCheckout(ctx, root, path)
			if err != nil {
				continue
			}
			remotes, err := p.git.RemoteURLs(ctx, workingDir)
			if err == nil && slices.ContainsFunc(remotes, func(remote string) bool { return matchesPullRequestRemote(remote, ref) }) {
				return ref, workingDir, nil
			}
		}
	}
	return app.PullRequestRef{}, "", fmt.Errorf("%w: this pull request must belong to a Git remote of the current project", app.ErrInvalidPullRequest)
}

func (p *PullRequests) Preview(ctx context.Context, id domain.SessionID, rawURL string) (app.PullRequestPreview, error) {
	ref, root, err := p.target(ctx, id, rawURL)
	if err != nil {
		return app.PullRequestPreview{}, err
	}
	return p.readPreview(ctx, root, ref)
}

// ReferencePreview reads a hosted snapshot for a chat attachment. Project-bound
// operations such as code review still resolve and validate the local checkout.
func (p *PullRequests) ReferencePreview(ctx context.Context, id domain.SessionID, rawURL string) (app.PullRequestPreview, error) {
	ref, err := app.ParsePullRequestURL(rawURL)
	if err != nil {
		return app.PullRequestPreview{}, err
	}
	session, err := p.sessions.GetSession(ctx, id)
	if err != nil {
		return app.PullRequestPreview{}, err
	}
	if session.Agent != domain.AgentNative || !session.ArchivedAt.IsZero() || (session.Worktree != nil && session.Worktree.Removed) {
		return app.PullRequestPreview{}, fmt.Errorf("%w: choose an active Native session", app.ErrInvalidPullRequest)
	}
	return p.readPreview(ctx, session.Cwd, ref)
}

func (p *PullRequests) readPreview(ctx context.Context, root string, ref app.PullRequestRef) (app.PullRequestPreview, error) {
	metadata, patch, err := p.hosts.ReadPullRequest(ctx, root, ref)
	if err != nil {
		return app.PullRequestPreview{}, err
	}
	if metadata.ChangedFiles > app.MaxChangeSnapshotFiles || len(patch) > app.MaxChangeSnapshotBytes {
		return app.PullRequestPreview{}, fmt.Errorf("%w: %w", app.ErrInvalidPullRequest, app.ErrLargeChangeSnapshot)
	}
	files, err := p.git.ParsePullRequestPatch(ctx, root, patch)
	if err != nil || len(files) != metadata.ChangedFiles {
		return app.PullRequestPreview{}, fmt.Errorf("%w: the host did not return a complete pull request diff", app.ErrPullRequestUnavailable)
	}
	encoded, err := json.Marshal(files)
	if err != nil {
		return app.PullRequestPreview{}, err
	}
	if len(encoded) > app.MaxChangeSnapshotBytes {
		return app.PullRequestPreview{}, fmt.Errorf("%w: %w", app.ErrInvalidPullRequest, app.ErrLargeChangeSnapshot)
	}
	digest := sha256.Sum256([]byte(ref.URL + "\n" + metadata.Base + "\n" + metadata.Head + "\n" + patch))
	return app.PullRequestPreview{PullRequestSubject: app.PullRequestSubject{PullRequestRef: ref, PullRequestMetadata: metadata},
		Snapshot: hex.EncodeToString(digest[:]), Files: files, Root: root}, nil
}

func (p *PullRequests) Selected(ctx context.Context, id domain.SessionID, selection app.PullRequestSelection) (app.PullRequestPreview, error) {
	if p == nil {
		return app.PullRequestPreview{}, app.ErrPullRequestUnavailable
	}
	preview, err := p.Preview(ctx, id, selection.URL)
	if err == nil && preview.Snapshot != selection.Snapshot {
		return app.PullRequestPreview{}, app.ErrPullRequestChanged
	}
	return preview, err
}

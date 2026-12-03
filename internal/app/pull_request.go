package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrInvalidPullRequest     = errors.New("invalid pull request")
	ErrPullRequestChanged     = errors.New("the pull request changed. Reload the pull request diff before continuing")
	ErrPullRequestUnavailable = errors.New("pull request unavailable")
)

const ChangePullRequest ChangeScope = "pull-request"

// MaxPullRequestFiles is the complete-snapshot limit for a hosted diff.
const MaxPullRequestFiles = maxChangeSnapshotFiles

type PullRequestSelection struct {
	URL      string `json:"url"`
	Snapshot string `json:"snapshot"`
}

type PullRequestRef struct {
	Host       string `json:"host"`
	Repository string `json:"repository"`
	Number     int64  `json:"number"`
	URL        string `json:"url"`
}

type PullRequestMetadata struct {
	Title        string `json:"title"`
	State        string `json:"state,omitempty"`
	Base         string `json:"base"`
	Head         string `json:"head"`
	BaseBranch   string `json:"baseBranch"`
	HeadBranch   string `json:"headBranch"`
	ChangedFiles int    `json:"changedFiles"`
}

type PullRequestSubject struct {
	PullRequestRef
	PullRequestMetadata
}

type PullRequestFile struct {
	Path string `json:"path"`
	Diff string `json:"diff"`
}

type PullRequestPreview struct {
	PullRequestSubject
	Snapshot string            `json:"snapshot"`
	Files    []PullRequestFile `json:"files"`
	root     string
}

type PullRequestGit interface {
	Toplevel(context.Context, string) (string, error)
	RemoteURLs(context.Context, string) ([]string, error)
	ParsePullRequestPatch(context.Context, string, string) ([]PullRequestFile, error)
}

type PullRequestReader interface {
	ReadPullRequest(context.Context, string, PullRequestRef) (PullRequestMetadata, string, error)
}

type PullRequests struct {
	sessions *Manager
	git      PullRequestGit
	hosts    PullRequestReader
}

func NewPullRequests(sessions *Manager, git PullRequestGit, hosts PullRequestReader) *PullRequests {
	return &PullRequests{sessions: sessions, git: git, hosts: hosts}
}

var gitHostPathPart = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

func ParsePullRequestURL(raw string) (PullRequestRef, error) {
	invalid := fmt.Errorf("%w: enter a GitHub.com pull request or GitLab.com merge request URL", ErrInvalidPullRequest)
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || strings.Contains(u.EscapedPath(), "%") {
		return PullRequestRef{}, invalid
	}
	host := strings.ToLower(u.Host)
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	var project []string
	var suffix []string
	var value, marker string
	switch {
	case host == "github.com" && len(parts) >= 4 && parts[2] == "pull":
		project, value, suffix, marker = parts[:2], parts[3], parts[4:], "/pull/"
	case host == "gitlab.com":
		index := slices.Index(parts, "-")
		if index < 2 || index+2 >= len(parts) || parts[index+1] != "merge_requests" {
			return PullRequestRef{}, invalid
		}
		project, value, suffix, marker = parts[:index], parts[index+2], parts[index+3:], "/-/merge_requests/"
	default:
		return PullRequestRef{}, invalid
	}
	if len(suffix) > 1 || (len(suffix) == 1 && !slices.Contains([]string{"files", "diffs", "commits", "checks"}, suffix[0])) {
		return PullRequestRef{}, invalid
	}
	for _, part := range project {
		if part == "." || part == ".." || !gitHostPathPart.MatchString(part) {
			return PullRequestRef{}, invalid
		}
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != value {
		return PullRequestRef{}, invalid
	}
	repo := strings.Join(project, "/")
	if host == "github.com" {
		repo = strings.ToLower(repo)
	}
	return PullRequestRef{Host: host, Repository: repo, Number: n, URL: "https://" + host + "/" + repo + marker + value}, nil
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

func matchesPullRequestRemote(raw string, ref PullRequestRef) bool {
	host, project := remoteHostAndPath(raw)
	return strings.EqualFold(host, ref.Host) && strings.EqualFold(project, ref.Repository)
}

func (p *PullRequests) target(ctx context.Context, id domain.SessionID, rawURL string) (PullRequestRef, string, error) {
	ref, err := ParsePullRequestURL(rawURL)
	if err != nil {
		return PullRequestRef{}, "", err
	}
	session, err := p.sessions.GetSession(ctx, id)
	if err != nil {
		return PullRequestRef{}, "", err
	}
	if session.Agent != domain.AgentNative || !session.ArchivedAt.IsZero() || (session.Worktree != nil && session.Worktree.Removed) {
		return PullRequestRef{}, "", fmt.Errorf("%w: choose an active Native session in the pull request's repository", ErrInvalidPullRequest)
	}
	root, err := p.git.Toplevel(ctx, session.Cwd)
	nested, canDiscover := p.git.(nestedGitCheckouts)
	if err != nil && (!canDiscover || !errors.Is(err, ErrNotRepository)) {
		return PullRequestRef{}, "", err
	}
	if err == nil {
		remotes, err := p.git.RemoteURLs(ctx, root)
		if err != nil {
			return PullRequestRef{}, "", fmt.Errorf("%w: could not read the current repository's Git remotes", ErrPullRequestUnavailable)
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
			return PullRequestRef{}, "", fmt.Errorf("%w: could not read Git checkouts in the current project", ErrPullRequestUnavailable)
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
	return PullRequestRef{}, "", fmt.Errorf("%w: this pull request must belong to a Git remote of the current project", ErrInvalidPullRequest)
}

func (p *PullRequests) Preview(ctx context.Context, id domain.SessionID, rawURL string) (PullRequestPreview, error) {
	ref, root, err := p.target(ctx, id, rawURL)
	if err != nil {
		return PullRequestPreview{}, err
	}
	return p.readPreview(ctx, root, ref)
}

// ReferencePreview reads a hosted snapshot for a chat attachment. Project-bound
// operations such as code review still resolve and validate the local checkout.
func (p *PullRequests) ReferencePreview(ctx context.Context, id domain.SessionID, rawURL string) (PullRequestPreview, error) {
	ref, err := ParsePullRequestURL(rawURL)
	if err != nil {
		return PullRequestPreview{}, err
	}
	session, err := p.sessions.GetSession(ctx, id)
	if err != nil {
		return PullRequestPreview{}, err
	}
	if session.Agent != domain.AgentNative || !session.ArchivedAt.IsZero() || (session.Worktree != nil && session.Worktree.Removed) {
		return PullRequestPreview{}, fmt.Errorf("%w: choose an active Native session", ErrInvalidPullRequest)
	}
	return p.readPreview(ctx, session.Cwd, ref)
}

func (p *PullRequests) readPreview(ctx context.Context, root string, ref PullRequestRef) (PullRequestPreview, error) {
	metadata, patch, err := p.hosts.ReadPullRequest(ctx, root, ref)
	if err != nil {
		return PullRequestPreview{}, err
	}
	if metadata.ChangedFiles > maxChangeSnapshotFiles || len(patch) > maxChangeSnapshotBytes {
		return PullRequestPreview{}, fmt.Errorf("%w: %w", ErrInvalidPullRequest, errLargeChangeSnapshot)
	}
	files, err := p.git.ParsePullRequestPatch(ctx, root, patch)
	if err != nil || len(files) != metadata.ChangedFiles {
		return PullRequestPreview{}, fmt.Errorf("%w: the host did not return a complete pull request diff", ErrPullRequestUnavailable)
	}
	encoded, err := json.Marshal(files)
	if err != nil {
		return PullRequestPreview{}, err
	}
	if len(encoded) > maxChangeSnapshotBytes {
		return PullRequestPreview{}, fmt.Errorf("%w: %w", ErrInvalidPullRequest, errLargeChangeSnapshot)
	}
	digest := sha256.Sum256([]byte(ref.URL + "\n" + metadata.Base + "\n" + metadata.Head + "\n" + patch))
	return PullRequestPreview{PullRequestSubject: PullRequestSubject{PullRequestRef: ref, PullRequestMetadata: metadata},
		Snapshot: hex.EncodeToString(digest[:]), Files: files, root: root}, nil
}

func (p *PullRequests) selected(ctx context.Context, id domain.SessionID, selection PullRequestSelection) (PullRequestPreview, error) {
	if p == nil {
		return PullRequestPreview{}, ErrPullRequestUnavailable
	}
	preview, err := p.Preview(ctx, id, selection.URL)
	if err == nil && preview.Snapshot != selection.Snapshot {
		return PullRequestPreview{}, ErrPullRequestChanged
	}
	return preview, err
}

func (preview PullRequestPreview) changeSnapshot() (changeSnapshot, error) {
	snapshot := changeSnapshot{root: preview.root, location: &ChangeLocation{Branch: preview.HeadBranch, Commit: preview.Head}}
	if len(preview.Files) == 0 {
		return snapshot, errEmptyChangeSnapshot
	}
	snapshot.files = make([]changeSnapshotFile, 0, len(preview.Files))
	for _, file := range preview.Files {
		snapshot.files = append(snapshot.files, changeSnapshotFile(file))
	}
	encoded, err := json.Marshal(snapshot.files)
	snapshot.input = encoded
	return snapshot, err
}

package githost

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type GitBoardReference struct {
	Host       string       `json:"host"`
	Repository string       `json:"repository"`
	Kind       GitBoardKind `json:"kind"`
	Number     int64        `json:"number"`
	URL        string       `json:"url"`
	Title      string       `json:"title,omitempty"`
}

type gitBoardReferenceReader interface {
	ReadGitBoardReference(context.Context, string, HostedRepository, GitBoardKind, int64) (GitBoardItem, error)
}

// Reference reads an explicitly linked item using the account for its host.
// Unlike board mutations, a link can point outside the active checkout.
func (b *GitBoard) Reference(ctx context.Context, session domain.SessionSnapshot, raw string) (GitBoardItem, error) {
	if session.Agent != domain.AgentNative || !session.ArchivedAt.IsZero() {
		return GitBoardItem{}, fmt.Errorf("%w: choose an active Native session", ErrInvalidGitBoard)
	}
	ref, err := ParseGitBoardItemURL(raw)
	if err != nil {
		return GitBoardItem{}, err
	}
	reader, ok := b.host.(gitBoardReferenceReader)
	if !ok {
		return GitBoardItem{}, app.ErrPullRequestUnavailable
	}
	repo := HostedRepository{Host: ref.Host, Repository: ref.Repository, URL: "https://" + ref.Host + "/" + ref.Repository}
	return reader.ReadGitBoardReference(ctx, session.Cwd, repo, ref.Kind, ref.Number)
}

// ParseGitBoardItemURL resolves a supported hosted issue or pull request to its canonical card.
func ParseGitBoardItemURL(raw string) (GitBoardReference, error) {
	if ref, err := app.ParsePullRequestURL(raw); err == nil {
		return GitBoardReference{Host: ref.Host, Repository: ref.Repository, Kind: GitBoardPullRequests, Number: ref.Number, URL: ref.URL}, nil
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || strings.Contains(u.EscapedPath(), "%") {
		return GitBoardReference{}, ErrInvalidGitBoard
	}
	host := strings.ToLower(u.Host)
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	var project []string
	switch {
	case host == "github.com" && len(parts) == 4 && parts[2] == "issues":
		project = parts[:2]
	case host == "gitlab.com" && len(parts) >= 5 && parts[len(parts)-3] == "-" && parts[len(parts)-2] == "issues":
		project = parts[:len(parts)-3]
	default:
		return GitBoardReference{}, ErrInvalidGitBoard
	}
	number, err := strconv.ParseInt(parts[len(parts)-1], 10, 64)
	if err != nil || number < 1 || slices.ContainsFunc(project, invalidRepositoryPart) {
		return GitBoardReference{}, ErrInvalidGitBoard
	}
	name := strings.Join(project, "/")
	if host == "github.com" {
		name = strings.ToLower(name)
	}
	repo := HostedRepository{Host: host, Repository: name, URL: "https://" + host + "/" + name}
	return GitBoardReference{Host: host, Repository: name, Kind: GitBoardIssues, Number: number, URL: GitBoardItemURL(repo, GitBoardIssues, number)}, nil
}

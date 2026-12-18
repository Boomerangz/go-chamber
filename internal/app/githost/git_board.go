package githost

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
)

var ErrInvalidGitBoard = errors.New("invalid Issues and PRs selection")

type HostedRepository struct {
	Host       string `json:"host"`
	Repository string `json:"repository"`
	URL        string `json:"url"`
	Checkout   string `json:"checkout,omitempty"`
}

type GitBoardRepositories struct {
	Root         string              `json:"root"`
	GitRoot      bool                `json:"gitRoot"`
	Repositories []HostedRepository  `json:"repositories"`
	Excluded     []GitBoardExclusion `json:"excluded,omitempty"`
}

type GitBoardKind string

const (
	GitBoardIssues       GitBoardKind = "issue"
	GitBoardPullRequests GitBoardKind = "pull-request"
)

type GitBoardQuery struct {
	Repository HostedRepository
	All        bool
	Kind       GitBoardKind
	State      string
	Search     string
	People     string
	Labels     []string
	Page       int
}

type GitBoardItem struct {
	Repository  *HostedRepository   `json:"repository,omitempty"`
	Kind        GitBoardKind        `json:"kind"`
	Number      int64               `json:"number"`
	Title       string              `json:"title"`
	Body        string              `json:"body,omitempty"`
	URL         string              `json:"url"`
	State       string              `json:"state"`
	StateReason string              `json:"stateReason,omitempty"`
	Author      string              `json:"author,omitempty"`
	Assignees   []string            `json:"assignees,omitempty"`
	Reviewers   []string            `json:"reviewers,omitempty"`
	Labels      []string            `json:"labels,omitempty"`
	Updated     time.Time           `json:"updated"`
	BaseBranch  string              `json:"baseBranch,omitempty"`
	HeadBranch  string              `json:"headBranch,omitempty"`
	Head        string              `json:"head,omitempty"`
	Draft       bool                `json:"draft,omitempty"`
	MergeState  *GitBoardMergeState `json:"mergeState,omitempty"`
}

type GitBoardPage struct {
	Items      []GitBoardItem      `json:"items"`
	More       bool                `json:"more"`
	Incomplete bool                `json:"incomplete,omitempty"`
	Exact      bool                `json:"exact,omitempty"`
	Excluded   []GitBoardExclusion `json:"excluded,omitempty"`
}

type GitBoardExclusion struct {
	Repository HostedRepository `json:"repository"`
	Reason     string           `json:"reason"`
}

type GitBoardDetail struct {
	Item         GitBoardItem        `json:"item"`
	Permissions  GitBoardPermissions `json:"permissions"`
	EditRevision string              `json:"editRevision,omitempty"`
	Checks       *GitBoardChecks     `json:"checks,omitempty"`
	MergeMethods []string            `json:"mergeMethods,omitempty"`
}

type GitBoardChecks struct {
	Status      string          `json:"status,omitempty"`
	URL         string          `json:"url,omitempty"`
	Items       []GitBoardCheck `json:"items"`
	Unavailable bool            `json:"unavailable,omitempty"`
	Incomplete  bool            `json:"incomplete,omitempty"`
}

type GitBoardMergeState struct {
	QueueRequired bool   `json:"queueRequired,omitempty"`
	Queued        bool   `json:"queued,omitempty"`
	QueueEntry    string `json:"queueEntry,omitempty"`
	QueuePosition int    `json:"queuePosition,omitempty"`
	AutoMergeAt   string `json:"autoMergeAt,omitempty"`
}

type GitBoardCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	URL    string `json:"url,omitempty"`
}

type GitBoardHost interface {
	ListGitBoardItems(context.Context, string, GitBoardQuery) (GitBoardPage, error)
	ReadGitBoardItem(context.Context, string, HostedRepository, GitBoardKind, int64) (GitBoardDetail, error)
	UpdateGitBoardItem(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardUpdate) (GitBoardItem, error)
	ListGitBoardBranches(context.Context, string, HostedRepository, int64, int) (GitBoardBranchPage, error)
	UpdateGitBoardBranch(context.Context, string, HostedRepository, int64, GitBoardBranchUpdate) error
	ListGitBoardLabels(context.Context, string, HostedRepository) ([]GitBoardLabel, error)
	ChangeGitBoardLabels(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardSelectionChange) (GitBoardSelectionResult, error)
	ListGitBoardPeople(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardPeopleRole) ([]GitBoardPerson, error)
	ChangeGitBoardPeople(context.Context, string, HostedRepository, GitBoardKind, int64, GitBoardPeopleRole, GitBoardSelectionChange) (GitBoardSelectionResult, error)
}

type GitBoardBranchPage struct {
	Branches []string `json:"branches"`
	More     bool     `json:"more"`
}

type GitBoardGit interface {
	Toplevel(context.Context, string) (string, error)
	RemoteURLs(context.Context, string) ([]string, error)
}

type nestedGitCheckouts interface {
	GitCheckouts(context.Context, string) ([]string, error)
	GitCheckout(context.Context, string, string) (string, error)
}

type GitBoard struct {
	git          GitBoardGit
	host         GitBoardHost
	checkout     *gitBoardCheckout
	discussions  *gitBoardDiscussions
	mergeWatcher *GitBoardMergeWatcher
}

func NewGitBoard(git GitBoardGit, host GitBoardHost) *GitBoard {
	return &GitBoard{git: git, host: host}
}

func (b *GitBoard) Repositories(ctx context.Context, dir string) (GitBoardRepositories, error) {
	root, gitRoot, err := gitBoardRoot(ctx, b.git, dir)
	if err != nil {
		return GitBoardRepositories{}, err
	}
	result := GitBoardRepositories{Root: root, GitRoot: gitRoot, Repositories: []HostedRepository{}}
	if gitRoot {
		repositories, err := b.remotes(ctx, root, "")
		if err != nil {
			return GitBoardRepositories{}, err
		}
		result.Repositories = append(result.Repositories, repositories...)
	}
	if nested, ok := b.git.(nestedGitCheckouts); ok {
		paths, err := nested.GitCheckouts(ctx, root)
		if err != nil {
			return GitBoardRepositories{}, fmt.Errorf("%w: could not read Git checkouts in the project folder", ErrInvalidGitBoard)
		}
		for _, path := range paths {
			checkout, err := nested.GitCheckout(ctx, root, path)
			if err != nil {
				continue
			}
			if repositories, err := b.checkoutRemotes(ctx, checkout, path); err == nil {
				for _, repo := range repositories {
					if supportedBoardHost(repo.Host) {
						result.Repositories = append(result.Repositories, repo)
					} else if !gitRoot {
						result.Excluded = append(result.Excluded, GitBoardExclusion{Repository: repo, Reason: GitBoardUnsupportedHost})
					}
				}
			}
		}
	}
	return result, nil
}

func gitBoardRoot(ctx context.Context, git GitBoardGit, dir string) (string, bool, error) {
	if !filepath.IsAbs(dir) {
		return "", false, fmt.Errorf("%w: choose a project folder", ErrInvalidGitBoard)
	}
	root, err := git.Toplevel(ctx, dir)
	if err == nil && root != "" {
		return root, true, nil
	}
	if _, ok := git.(nestedGitCheckouts); ok && errors.Is(err, app.ErrNotRepository) {
		return filepath.Clean(dir), false, nil
	}
	return "", false, fmt.Errorf("%w: the project folder is not in a Git repository", ErrInvalidGitBoard)
}

func (b *GitBoard) remotes(ctx context.Context, root, checkout string) ([]HostedRepository, error) {
	repos, err := b.checkoutRemotes(ctx, root, checkout)
	return slices.DeleteFunc(repos, func(repo HostedRepository) bool { return !supportedBoardHost(repo.Host) }), err
}

func supportedBoardHost(host string) bool { return host == "github.com" || host == "gitlab.com" }

func (b *GitBoard) checkoutRemotes(ctx context.Context, root, checkout string) ([]HostedRepository, error) {
	urls, err := b.git.RemoteURLs(ctx, root)
	if err != nil {
		return nil, fmt.Errorf("%w: could not read the project's Git remotes", app.ErrPullRequestUnavailable)
	}
	var result []HostedRepository
	for _, raw := range urls {
		host, path := remoteHostAndPath(raw)
		if host == "" || invalidRepositoryPart(host) {
			continue
		}
		parts := strings.Split(path, "/")
		if len(parts) < 2 || (host == "github.com" && len(parts) != 2) || slices.ContainsFunc(parts, invalidRepositoryPart) {
			continue
		}
		if host == "github.com" {
			path = strings.ToLower(path)
		}
		repo := HostedRepository{Host: host, Repository: path, URL: "https://" + host + "/" + path, Checkout: checkout}
		if !slices.Contains(result, repo) {
			result = append(result, repo)
		}
	}
	return result, nil
}

func invalidRepositoryPart(part string) bool {
	return part == "." || part == ".." || !app.ValidGitHostPathPart(part)
}

func (b *GitBoard) target(ctx context.Context, dir string, target HostedRepository) (string, HostedRepository, error) {
	root, gitRoot, err := gitBoardRoot(ctx, b.git, dir)
	if err != nil {
		return "", HostedRepository{}, err
	}
	if target.Checkout != "" {
		if nested, ok := b.git.(nestedGitCheckouts); ok {
			root, err = nested.GitCheckout(ctx, root, target.Checkout)
			if err != nil {
				return "", HostedRepository{}, fmt.Errorf("%w: the selected checkout is no longer in the project", ErrInvalidGitBoard)
			}
		} else {
			return "", HostedRepository{}, ErrInvalidGitBoard
		}
	} else if !gitRoot {
		return "", HostedRepository{}, fmt.Errorf("%w: choose a repository inside the project", ErrInvalidGitBoard)
	}
	repos, err := b.remotes(ctx, root, target.Checkout)
	if err != nil {
		return "", HostedRepository{}, err
	}
	for _, repo := range repos {
		if repo.Host == target.Host && repo.Repository == target.Repository {
			return root, repo, nil
		}
	}
	return "", HostedRepository{}, fmt.Errorf("%w: select one of the project's Git remotes", ErrInvalidGitBoard)
}

func (b *GitBoard) List(ctx context.Context, dir string, query GitBoardQuery) (GitBoardPage, error) {
	if !validBoardKind(query.Kind) || !slices.Contains([]string{"open", "closed", "all", "merged"}, query.State) ||
		query.Page < 1 || query.Page > 1000 || len(query.Search) > 512 || len(query.Labels) > 100 ||
		!slices.Contains([]string{"", "assigned", "created", "review"}, query.People) ||
		(query.Kind == GitBoardIssues && (query.State == "merged" || query.People == "review")) {
		return GitBoardPage{}, ErrInvalidGitBoard
	}
	query.Search = strings.TrimSpace(query.Search)
	if slices.ContainsFunc(query.Labels, func(name string) bool { return !validBoardLabelName(name) }) {
		return GitBoardPage{}, fmt.Errorf("%w: invalid label filter", ErrInvalidGitBoard)
	}
	if query.All {
		return b.listGroup(ctx, dir, query)
	}
	root, repo, err := b.target(ctx, dir, query.Repository)
	if err != nil {
		return GitBoardPage{}, err
	}
	query.Repository = repo
	if repo.Host == "gitlab.com" && slices.ContainsFunc(query.Labels, func(name string) bool {
		return strings.Contains(name, ",")
	}) {
		return GitBoardPage{}, fmt.Errorf("%w: invalid label filter", ErrInvalidGitBoard)
	}
	kind, number, err := parseBoardSearch(repo, query.Kind, query.Search)
	if err != nil {
		return GitBoardPage{}, err
	}
	if number > 0 {
		detail, err := b.host.ReadGitBoardItem(ctx, root, repo, kind, number)
		if err != nil {
			return GitBoardPage{}, err
		}
		return GitBoardPage{Items: []GitBoardItem{detail.Item}, Exact: true}, nil
	}
	return b.host.ListGitBoardItems(ctx, root, query)
}

func (b *GitBoard) Detail(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64) (GitBoardDetail, error) {
	if !validBoardKind(kind) || number < 1 {
		return GitBoardDetail{}, ErrInvalidGitBoard
	}
	root, target, err := b.target(ctx, dir, repo)
	if err != nil {
		return GitBoardDetail{}, err
	}
	return b.host.ReadGitBoardItem(ctx, root, target, kind, number)
}

func (b *GitBoard) Branches(ctx context.Context, dir string, repo HostedRepository, kind GitBoardKind, number int64, page int) (GitBoardBranchPage, error) {
	if kind != GitBoardPullRequests || number < 1 || page < 1 || page > 1000 {
		return GitBoardBranchPage{}, ErrInvalidGitBoard
	}
	root, target, err := b.target(ctx, dir, repo)
	if err != nil {
		return GitBoardBranchPage{}, err
	}
	return b.host.ListGitBoardBranches(ctx, root, target, number, page)
}

func validBoardKind(kind GitBoardKind) bool {
	return kind == GitBoardIssues || kind == GitBoardPullRequests
}

func GitBoardItemURL(repo HostedRepository, kind GitBoardKind, number int64) string {
	path := "/issues/"
	if kind == GitBoardPullRequests {
		path = "/pull/"
	}
	if repo.Host == "gitlab.com" {
		path = "/-/issues/"
		if kind == GitBoardPullRequests {
			path = "/-/merge_requests/"
		}
	}
	return repo.URL + path + strconv.FormatInt(number, 10)
}

func parseBoardSearch(repo HostedRepository, kind GitBoardKind, value string) (GitBoardKind, int64, error) {
	if looksLikeBoardLink(value) {
		if ref, err := ParseGitBoardItemURL(value); err == nil && ref.Host == repo.Host && strings.EqualFold(ref.Repository, repo.Repository) {
			return ref.Kind, ref.Number, nil
		}
		return kind, 0, fmt.Errorf("%w: this link must belong to the selected repository", ErrInvalidGitBoard)
	}
	if n, err := strconv.ParseInt(strings.TrimLeft(value, "#!"), 10, 64); err == nil && n > 0 {
		if strings.HasPrefix(value, "!") {
			kind = GitBoardPullRequests
		} else if repo.Host == "gitlab.com" && strings.HasPrefix(value, "#") {
			kind = GitBoardIssues
		}
		return kind, n, nil
	}
	return kind, 0, nil
}

func looksLikeBoardLink(value string) bool {
	scheme, _, ok := strings.Cut(value, "://")
	return ok && scheme != "" && !strings.ContainsAny(scheme, ": \"\t\r\n")
}

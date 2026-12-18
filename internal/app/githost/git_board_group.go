package githost

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
)

const (
	GitBoardUnsupportedHost = "unsupported_host"
	GitBoardUnavailableRepo = "unavailable"
)

type gitBoardGroupHost interface {
	ListGitBoardGroup(context.Context, string, []HostedRepository, GitBoardQuery, int64) (GitBoardPage, error)
}

func (b *GitBoard) listGroup(ctx context.Context, dir string, query GitBoardQuery) (GitBoardPage, error) {
	if query.Repository != (HostedRepository{}) {
		return GitBoardPage{}, ErrInvalidGitBoard
	}
	group, err := b.Repositories(ctx, dir)
	if err != nil {
		return GitBoardPage{}, err
	}
	if group.GitRoot {
		return GitBoardPage{}, fmt.Errorf("%w: choose a folder containing multiple Git checkouts", ErrInvalidGitBoard)
	}
	var repositories []HostedRepository
	page := GitBoardPage{Items: []GitBoardItem{}, Excluded: group.Excluded}
	seen := make(map[string]bool)
	for _, repo := range group.Repositories {
		if repo.Host != "github.com" {
			page.Excluded = append(page.Excluded, GitBoardExclusion{Repository: repo, Reason: GitBoardUnsupportedHost})
		} else if !seen[repo.Repository] {
			repositories = append(repositories, repo)
			seen[repo.Repository] = true
		}
	}
	var number int64
	if looksLikeBoardLink(query.Search) {
		ref, err := ParseGitBoardItemURL(query.Search)
		at := slices.IndexFunc(repositories, func(repo HostedRepository) bool {
			return repo.Host == ref.Host && strings.EqualFold(repo.Repository, ref.Repository)
		})
		if err != nil || at < 0 {
			return GitBoardPage{}, fmt.Errorf("%w: this link must belong to a GitHub repository in the project", ErrInvalidGitBoard)
		}
		query.Repository = repositories[at]
		query.Kind, number = ref.Kind, ref.Number
	} else {
		query.Kind, number, err = parseBoardSearch(HostedRepository{Host: "github.com"}, query.Kind, query.Search)
		if err != nil {
			return GitBoardPage{}, err
		}
	}
	if len(repositories) == 0 {
		return page, nil
	}
	host, ok := b.host.(gitBoardGroupHost)
	if !ok {
		return GitBoardPage{}, app.ErrPullRequestUnavailable
	}
	result, err := host.ListGitBoardGroup(ctx, group.Root, repositories, query, number)
	if err != nil {
		return GitBoardPage{}, err
	}
	result.Excluded = append(result.Excluded, page.Excluded...)
	return result, nil
}

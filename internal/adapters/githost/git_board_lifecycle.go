package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func (c CLI) ListGitBoardBranches(ctx context.Context, dir string, repo appgithost.HostedRepository, number int64, page int) (appgithost.GitBoardBranchPage, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	const kind = appgithost.GitBoardPullRequests
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" {
		return appgithost.GitBoardBranchPage{}, appgithost.ErrInvalidGitBoard
	}
	read := c.activityReader(dir, cli, repo.Host)
	record, err := readBoardRecord(ctx, read, cli, endpoint, kind, number)
	if err != nil {
		return appgithost.GitBoardBranchPage{}, err
	}
	item := record.item(repo, kind)
	if item.State != "open" {
		return appgithost.GitBoardBranchPage{}, appgithost.ErrGitBoardChanged
	}
	if !c.boardPermissions(ctx, dir, repo, kind, number).Edit {
		return appgithost.GitBoardBranchPage{}, appgithost.ErrGitBoardDenied
	}
	path := "repos/" + repo.Repository + "/branches"
	if cli == "glab" {
		path = "projects/" + url.PathEscape(repo.Repository) + "/repository/branches"
	}
	var branches []struct{ Name string }
	if err := read(ctx, path+"?"+boardPageParams(page).Encode(), &branches); err != nil {
		return appgithost.GitBoardBranchPage{}, err
	}
	result := appgithost.GitBoardBranchPage{Branches: make([]string, 0, len(branches)), More: len(branches) == boardPageSize}
	for _, branch := range branches {
		if branch.Name != "" && branch.Name != item.BaseBranch {
			result.Branches = append(result.Branches, branch.Name)
		}
	}
	return result, nil
}

func (c CLI) setBoardDraft(ctx context.Context, dir, cli string, repo appgithost.HostedRepository, endpoint, nodeID string, item appgithost.GitBoardItem,
	draft bool,
) (appgithost.GitBoardItem, error) {
	if item.Draft == draft {
		return item, nil
	}
	var query string
	var input map[string]any
	if cli == "glab" {
		query = `mutation BoardDraft($input: MergeRequestSetDraftInput!) {
			result: mergeRequestSetDraft(input: $input) { errors mergeRequest { draft } }
		}`
		input = map[string]any{"projectPath": repo.Repository, "iid": strconv.FormatInt(item.Number, 10), "draft": draft}
	} else {
		if nodeID == "" {
			return appgithost.GitBoardItem{}, fmt.Errorf("%w: GitHub did not include the pull request ID", app.ErrPullRequestUnavailable)
		}
		query = `mutation BoardDraft($input: MarkPullRequestReadyForReviewInput!) {
			result: markPullRequestReadyForReview(input: $input) { pullRequest { isDraft } }
		}`
		if draft {
			query = `mutation BoardDraft($input: ConvertPullRequestToDraftInput!) {
				result: convertPullRequestToDraft(input: $input) { pullRequest { isDraft } }
			}`
		}
		input = map[string]any{"pullRequestId": nodeID}
	}
	post := c.postReview(ctx, dir, cli, repo.Host)
	status, raw, writeErr := post("graphql", map[string]any{"query": query, "variables": map[string]any{"input": input}})
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound {
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
	}
	var response struct {
		Errors []json.RawMessage
		Data   struct {
			Result struct{ Errors []string }
		}
	}
	parsed := json.Unmarshal([]byte(raw), &response)
	// The host may change the title when switching draft state, or may apply the change before a connection drops.
	saved, readErr := readBoardRecord(ctx, c.activityReader(dir, cli, repo.Host), cli, endpoint, item.Kind, item.Number)
	if readErr == nil {
		updated := saved.item(repo, item.Kind)
		if updated.State != "open" {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		if updated.Draft == draft {
			return updated, nil
		}
		if parsed == nil && (len(response.Errors) > 0 || len(response.Data.Result.Errors) > 0) {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
		}
	}
	if writeErr == nil && status == http.StatusConflict {
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
	}
	return appgithost.GitBoardItem{}, fmt.Errorf("%w: the Git host could not confirm the draft change. Refresh the preview before retrying", app.ErrPullRequestUnavailable)
}

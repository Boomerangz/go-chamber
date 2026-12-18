package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func (c CLI) mergeBoardItem(ctx context.Context, dir, cli string, repo appgithost.HostedRepository, endpoint string,
	record hostBoardItem, item appgithost.GitBoardItem, change appgithost.GitBoardUpdate,
) (appgithost.GitBoardItem, error) {
	if item.Head == "" || item.BaseBranch == "" || item.Head != change.Head || item.BaseBranch != change.BaseBranch {
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
	}
	if item.State == "merged" {
		return item, nil
	}
	if item.State != "open" {
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
	}
	if item.Draft && (change.Action == "merge" || change.Action == "auto-merge") {
		return appgithost.GitBoardItem{}, fmt.Errorf("%w: mark the draft ready for review before merging", appgithost.ErrGitBoardMergeBlocked)
	}
	payload := map[string]string{"sha": item.Head}
	if cli == "gh" {
		permissions, merge := c.boardAccess(ctx, dir, repo, appgithost.GitBoardPullRequests, item.Number)
		if !permissions.ManageMerge {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
		}
		if change.Action == "merge" || change.Action == "auto-merge" {
			if !slices.Contains(merge.methods, change.MergeMethod) {
				return appgithost.GitBoardItem{}, fmt.Errorf("%w: this merge method is no longer available", appgithost.ErrGitBoardMergeBlocked)
			}
		}
		if change.Action != "merge" || change.MergeMethod == "queue" {
			return c.changeGitHubBoardMergeState(ctx, dir, repo, record.NodeID, item, permissions, merge, change)
		}
		if merge.state != nil && !merge.matches(item) {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		if merge.state != nil && (merge.state.Queued || merge.state.AutoMergeAt != "") {
			return appgithost.GitBoardItem{}, fmt.Errorf("%w: the pull request is already scheduled to merge", appgithost.ErrGitBoardMergeBlocked)
		}
		payload["merge_method"] = change.MergeMethod
	} else if !record.User.CanMerge {
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
	}
	body, _ := json.Marshal(payload)
	send := c.activityWrite
	if send == nil {
		send = sendAPI
	}
	status, response, err := send(ctx, dir, cli, repo.Host, http.MethodPut, endpoint+"/merge", body)
	switch status {
	case http.StatusConflict, http.StatusPreconditionFailed:
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
	case http.StatusBadRequest, http.StatusMethodNotAllowed, http.StatusUnprocessableEntity:
		return appgithost.GitBoardItem{}, fmt.Errorf("%w: the Git host could not merge this change. Check its rules and status", appgithost.ErrGitBoardMergeBlocked)
	}
	if err == nil && status == http.StatusOK {
		if saved, ok := mergedBoardResponse(cli, repo, response, item); ok {
			return saved, nil
		}
	}
	// The request may have reached the host even when no usable response came back.
	saved, readErr := readBoardRecord(ctx, c.activityReader(dir, cli, repo.Host), cli, endpoint, appgithost.GitBoardPullRequests, item.Number)
	if readErr == nil {
		updated := saved.item(repo, appgithost.GitBoardPullRequests)
		if sameBoardMerge(updated, item) {
			return updated, nil
		}
	}
	return appgithost.GitBoardItem{}, fmt.Errorf("%w: the Git host could not confirm the merge. Refresh the preview before retrying", app.ErrPullRequestUnavailable)
}

func mergedBoardResponse(cli string, repo appgithost.HostedRepository, response string, item appgithost.GitBoardItem) (appgithost.GitBoardItem, bool) {
	if cli == "gh" {
		var result struct{ Merged bool }
		if json.Unmarshal([]byte(response), &result) == nil && result.Merged {
			item.State = "merged"
			return item, true
		}
		return appgithost.GitBoardItem{}, false
	}
	var record hostBoardItem
	if json.Unmarshal([]byte(response), &record) != nil {
		return appgithost.GitBoardItem{}, false
	}
	updated := record.item(repo, appgithost.GitBoardPullRequests)
	return updated, sameBoardMerge(updated, item)
}

func sameBoardMerge(updated, expected appgithost.GitBoardItem) bool {
	return updated.State == "merged" && updated.Number == expected.Number && updated.Head == expected.Head && updated.BaseBranch == expected.BaseBranch
}

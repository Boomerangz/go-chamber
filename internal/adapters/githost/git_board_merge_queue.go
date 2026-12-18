package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

type boardMergeAccess struct {
	methods []string
	head    string
	base    string
	status  string
	state   *appgithost.GitBoardMergeState
}

func (a boardMergeAccess) matches(item appgithost.GitBoardItem) bool {
	return a.head != "" && a.base == item.BaseBranch && strings.EqualFold(a.head, item.Head)
}

type githubMergeQueueEntry struct {
	ID       string
	Position int
}

type githubMergeState struct {
	IsInMergeQueue   bool
	MergeQueueEntry  *githubMergeQueueEntry
	AutoMergeRequest *struct{ EnabledAt string }
}

func (s githubMergeState) boardState(required bool) *appgithost.GitBoardMergeState {
	if !required && !s.IsInMergeQueue && s.MergeQueueEntry == nil && s.AutoMergeRequest == nil {
		return nil
	}
	state := &appgithost.GitBoardMergeState{QueueRequired: required, Queued: s.IsInMergeQueue || s.MergeQueueEntry != nil}
	if s.MergeQueueEntry != nil {
		state.QueueEntry = s.MergeQueueEntry.ID
		state.QueuePosition = s.MergeQueueEntry.Position
	}
	if s.AutoMergeRequest != nil {
		state.AutoMergeAt = s.AutoMergeRequest.EnabledAt
	}
	return state
}

func (c CLI) changeGitHubBoardMergeState(ctx context.Context, dir string, repo appgithost.HostedRepository, nodeID string, item appgithost.GitBoardItem,
	permissions appgithost.GitBoardPermissions, merge boardMergeAccess, change appgithost.GitBoardUpdate,
) (appgithost.GitBoardItem, error) {
	if !merge.matches(item) || (merge.status != "" && merge.status != "OPEN") {
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
	}
	if nodeID == "" {
		return appgithost.GitBoardItem{}, fmt.Errorf("%w: GitHub did not include the pull request ID", app.ErrPullRequestUnavailable)
	}
	item.MergeState = merge.state
	var state appgithost.GitBoardMergeState
	if merge.state != nil {
		state = *merge.state
	}
	var query string
	input := map[string]string{"pullRequestId": nodeID, "expectedHeadOid": item.Head}
	switch change.Action {
	case "merge":
		if state.Queued {
			return item, nil
		}
		if state.AutoMergeAt != "" {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		query = `mutation BoardEnqueue($input: EnqueuePullRequestInput!) {
			result: enqueuePullRequest(input: $input) { mergeQueueEntry { id position } }
		}`
	case "dequeue":
		if !state.Queued {
			return item, nil
		}
		if state.QueueEntry == "" || state.QueueEntry != change.QueueEntry {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		query = `mutation BoardDequeue($input: DequeuePullRequestInput!) {
			result: dequeuePullRequest(input: $input) { mergeQueueEntry { id } }
		}`
		input = map[string]string{"id": nodeID}
	case "auto-merge":
		if state.Queued || state.AutoMergeAt != "" {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		if !permissions.AutoMerge {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
		}
		query = `mutation BoardEnableAutoMerge($input: EnablePullRequestAutoMergeInput!) {
			result: enablePullRequestAutoMerge(input: $input) {
				pullRequest { id state isInMergeQueue mergeQueueEntry { id position } autoMergeRequest { enabledAt } }
			}
		}`
		if change.MergeMethod != "queue" {
			input["mergeMethod"] = strings.ToUpper(change.MergeMethod)
		}
	case "cancel-auto-merge":
		if state.Queued || state.AutoMergeAt != change.AutoMergeAt {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		query = `mutation BoardDisableAutoMerge($input: DisablePullRequestAutoMergeInput!) {
			result: disablePullRequestAutoMerge(input: $input) {
				pullRequest { id state isInMergeQueue mergeQueueEntry { id position } autoMergeRequest { enabledAt } }
			}
		}`
		input = map[string]string{"pullRequestId": nodeID}
	default:
		return appgithost.GitBoardItem{}, appgithost.ErrInvalidGitBoard
	}
	post := c.postReview(ctx, dir, "gh", repo.Host)
	status, raw, writeErr := post("graphql", map[string]any{"query": query, "variables": map[string]any{"input": input}})
	switch status {
	case http.StatusConflict, http.StatusPreconditionFailed:
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
	}
	candidate := item
	changed, rejected := githubMergeChangeResult(raw, nodeID, change, &candidate, &state)
	if status == http.StatusOK && writeErr == nil && changed {
		candidate.MergeState = &state
		return candidate, nil
	}
	_, observed := c.boardAccess(ctx, dir, repo, appgithost.GitBoardPullRequests, item.Number)
	if observed.matches(item) {
		var current appgithost.GitBoardMergeState
		if observed.state != nil {
			current = *observed.state
		}
		if (observed.status == "MERGED" && (change.Action == "merge" || change.Action == "auto-merge")) ||
			(observed.status == "OPEN" && mergeChangeObserved(change.Action, current)) {
			if observed.status == "MERGED" {
				item.State = "merged"
			}
			item.MergeState = &current
			return item, nil
		}
	}
	if rejected || status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
		return appgithost.GitBoardItem{}, fmt.Errorf("%w: GitHub rejected the merge request. Check its merge requirements and refresh the preview", appgithost.ErrGitBoardMergeBlocked)
	}
	return appgithost.GitBoardItem{}, fmt.Errorf("%w: GitHub could not confirm the change. Refresh the preview before retrying", app.ErrPullRequestUnavailable)
}

func githubMergeChangeResult(raw, nodeID string, change appgithost.GitBoardUpdate, item *appgithost.GitBoardItem, state *appgithost.GitBoardMergeState) (changed, rejected bool) {
	var response struct {
		Errors []json.RawMessage
		Data   struct {
			Result struct {
				MergeQueueEntry *githubMergeQueueEntry
				PullRequest     struct {
					ID    string
					State string
					githubMergeState
				}
			}
		}
	}
	if json.Unmarshal([]byte(raw), &response) != nil {
		return false, false
	}
	if len(response.Errors) > 0 {
		return false, true
	}
	result := response.Data.Result
	switch change.Action {
	case "merge":
		if entry := result.MergeQueueEntry; entry != nil && entry.ID != "" {
			state.Queued, state.QueueEntry, state.QueuePosition = true, entry.ID, entry.Position
			return true, false
		}
	case "dequeue":
		if entry := result.MergeQueueEntry; entry != nil && entry.ID == change.QueueEntry {
			state.Queued, state.QueueEntry, state.QueuePosition = false, "", 0
			return true, false
		}
	default:
		pr := result.PullRequest
		if pr.ID == nodeID {
			if updated := pr.boardState(state.QueueRequired); updated != nil {
				*state = *updated
			} else {
				*state = appgithost.GitBoardMergeState{}
			}
			if pr.State == "MERGED" && change.Action == "auto-merge" {
				item.State = "merged"
				return true, false
			}
			return pr.State == "OPEN" && mergeChangeObserved(change.Action, *state), false
		}
	}
	return false, false
}

func mergeChangeObserved(action string, state appgithost.GitBoardMergeState) bool {
	switch action {
	case "merge":
		return state.Queued
	case "dequeue":
		return !state.Queued
	case "auto-merge":
		return state.AutoMergeAt != "" || state.Queued
	case "cancel-auto-merge":
		return state.AutoMergeAt == "" && !state.Queued
	default:
		return false
	}
}

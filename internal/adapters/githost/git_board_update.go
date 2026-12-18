package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func (c CLI) boardPermissions(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64) appgithost.GitBoardPermissions {
	permissions, _ := c.boardAccess(ctx, dir, repo, kind, number)
	return permissions
}

func (c CLI) boardAccess(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64) (appgithost.GitBoardPermissions, boardMergeAccess) {
	cli := "gh"
	selector := "issue"
	mergeFields := ""
	itemFields := ""
	if kind == appgithost.GitBoardPullRequests {
		selector = "pullRequest"
		mergeFields = "mergeCommitAllowed squashMergeAllowed rebaseMergeAllowed autoMergeAllowed"
		itemFields = `updateBranch: viewerCanUpdateBranch headRefOid baseRefName state
			isMergeQueueEnabled isInMergeQueue mergeQueueEntry { id position }
			autoMergeRequest { enabledAt }`
	}
	owner, name, _ := strings.Cut(repo.Repository, "/")
	variables := map[string]any{"owner": owner, "name": name, "number": number}
	query := `query BoardPermissions($owner: String!, $name: String!, $number: Int!) {
		project: repository(owner: $owner, name: $name) {
			viewerPermission isArchived ` + mergeFields + `
			item: ` + selector + `(number: $number) { edit: viewerCanUpdate close: viewerCanClose reopen: viewerCanReopen labels: viewerCanLabel assignees: viewerCanAssign ` + itemFields + ` }
		}
	}`
	if repo.Host == "gitlab.com" {
		cli = "glab"
		permissionFields := "edit: updateIssue close: updateIssue reopen: reopenIssue labels: adminIssue assignees: adminIssue"
		if kind == appgithost.GitBoardPullRequests {
			selector = "mergeRequest"
			permissionFields = "edit: updateMergeRequest close: updateMergeRequest reopen: updateMergeRequest labels: adminMergeRequest reviewers: updateMergeRequest updateBranch: pushToSourceBranch"
		}
		variables = map[string]any{"path": repo.Repository, "iid": strconv.FormatInt(number, 10)}
		query = `query BoardPermissions($path: ID!, $iid: String!) {
			project(fullPath: $path) { isArchived: archived item: ` + selector + `(iid: $iid) { userPermissions { ` + permissionFields + ` } } }
		}`
	}
	post := c.write
	if post == nil {
		post = writeAPI
	}
	// Some read-only or public access tokens cannot query permissions. Keep the preview usable.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	payload, _ := json.Marshal(map[string]any{"query": query, "variables": variables})
	status, response, err := post(ctx, dir, cli, repo.Host, "graphql", payload)
	if err != nil || status != http.StatusOK {
		return appgithost.GitBoardPermissions{}, boardMergeAccess{}
	}
	var result struct {
		Errors []json.RawMessage
		Data   struct {
			Project struct {
				IsArchived         bool
				ViewerPermission   string
				MergeCommitAllowed bool
				SquashMergeAllowed bool
				RebaseMergeAllowed bool
				AutoMergeAllowed   bool
				Item               struct {
					appgithost.GitBoardPermissions
					UserPermissions     *appgithost.GitBoardPermissions
					HeadRefOID          string
					BaseRefName         string
					State               string
					IsMergeQueueEnabled bool
					githubMergeState
				}
			}
		}
	}
	if json.Unmarshal([]byte(response), &result) != nil || len(result.Errors) > 0 || result.Data.Project.IsArchived {
		return appgithost.GitBoardPermissions{}, boardMergeAccess{}
	}
	project := result.Data.Project
	item := project.Item
	if item.UserPermissions != nil {
		return *item.UserPermissions, boardMergeAccess{}
	}
	permissions := item.GitBoardPermissions
	var merge boardMergeAccess
	if cli == "gh" && kind == appgithost.GitBoardPullRequests {
		merge.head, merge.base, merge.status = item.HeadRefOID, item.BaseRefName, item.State
		merge.state = item.boardState(item.IsMergeQueueEnabled)
		switch project.ViewerPermission {
		case "ADMIN", "MAINTAIN", "WRITE":
			permissions.ManageMerge = true
			permissions.AutoMerge = project.AutoMergeAllowed || item.IsMergeQueueEnabled
			if item.IsMergeQueueEnabled {
				merge.methods = []string{"queue"}
			} else {
				if project.MergeCommitAllowed {
					merge.methods = append(merge.methods, "merge")
				}
				if project.SquashMergeAllowed {
					merge.methods = append(merge.methods, "squash")
				}
				if project.RebaseMergeAllowed {
					merge.methods = append(merge.methods, "rebase")
				}
			}
			permissions.Reviewers = true
		case "TRIAGE":
			permissions.Reviewers = true
		case "":
			// Repository viewerPermission is null for GitHub App credentials.
			permissions.Reviewers = permissions.Assignees
		}
	}
	return permissions, merge
}

func (c CLI) UpdateGitBoardItem(ctx context.Context, dir string, repo appgithost.HostedRepository, kind appgithost.GitBoardKind, number int64, change appgithost.GitBoardUpdate) (appgithost.GitBoardItem, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" {
		return appgithost.GitBoardItem{}, appgithost.ErrInvalidGitBoard
	}
	read := c.activityReader(dir, cli, repo.Host)
	record, err := readBoardRecord(ctx, read, cli, endpoint, kind, number)
	if err != nil {
		return appgithost.GitBoardItem{}, err
	}
	item := record.item(repo, kind)
	switch change.Action {
	case "merge", "dequeue", "auto-merge", "cancel-auto-merge":
		if kind != appgithost.GitBoardPullRequests {
			return appgithost.GitBoardItem{}, appgithost.ErrInvalidGitBoard
		}
		return c.mergeBoardItem(ctx, dir, cli, repo, endpoint, record, item, change)
	}
	switch change.Action {
	case "draft", "ready", "retarget":
		if kind != appgithost.GitBoardPullRequests || item.State != "open" {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		if !c.boardPermissions(ctx, dir, repo, kind, number).Edit {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
		}
	}
	payload := make(map[string]any)
	var targetState string
	method := "PATCH"
	if cli == "glab" {
		method = "PUT"
	}
	switch change.Action {
	case "draft", "ready":
		return c.setBoardDraft(ctx, dir, cli, repo, endpoint, record.NodeID, item, change.Action == "draft")
	case "retarget":
		if item.BaseBranch == change.TargetBranch {
			return item, nil
		}
		if item.BaseBranch != change.BaseBranch {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		if cli == "gh" {
			payload["base"] = change.TargetBranch
		} else {
			payload["target_branch"] = change.TargetBranch
		}
	case "edit":
		if change.Revision != item.TextRevision() {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		if change.Title != item.Title {
			payload["title"] = change.Title
		}
		if change.Body != item.Body {
			if cli == "glab" {
				payload["description"] = gitLabNoteText(change.Body)
			} else {
				payload["body"] = change.Body
			}
		}
		if len(payload) == 0 {
			return item, nil
		}
		if cli == "glab" && record.LockVersion != nil {
			payload["lock_version"] = *record.LockVersion
		}
	case "close", "reopen":
		stateBefore, stateAfter := "open", "closed"
		if change.Action == "reopen" {
			stateBefore, stateAfter = stateAfter, stateBefore
		}
		if item.State != stateBefore {
			return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
		}
		targetState = stateAfter
		if cli == "glab" {
			payload["state_event"] = change.Action
		} else {
			payload["state"] = stateAfter
			if change.Reason != "" {
				payload["state_reason"] = change.Reason
			}
		}
	default:
		return appgithost.GitBoardItem{}, appgithost.ErrInvalidGitBoard
	}
	body, _ := json.Marshal(payload)
	send := c.activityWrite
	if send == nil {
		send = sendAPI
	}
	status, response, err := send(ctx, dir, cli, repo.Host, method, endpoint, body)
	switch status {
	case http.StatusConflict, http.StatusPreconditionFailed:
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardChanged
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
	case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusMethodNotAllowed:
		return appgithost.GitBoardItem{}, fmt.Errorf("%w: the host rejected this update", appgithost.ErrInvalidGitBoard)
	}
	var saved hostBoardItem
	if err != nil || status != http.StatusOK || json.Unmarshal([]byte(response), &saved) != nil {
		return appgithost.GitBoardItem{}, fmt.Errorf("%w: the host could not confirm the update. Refresh the preview before retrying", app.ErrPullRequestUnavailable)
	}
	updated := saved.item(repo, kind)
	if updated.Number != number {
		return appgithost.GitBoardItem{}, fmt.Errorf("%w: the host returned a different item", app.ErrPullRequestUnavailable)
	}
	if targetState != "" && updated.State != targetState {
		return appgithost.GitBoardItem{}, appgithost.ErrGitBoardDenied
	}
	if change.Action == "retarget" && updated.BaseBranch != change.TargetBranch {
		return appgithost.GitBoardItem{}, fmt.Errorf("%w: the host did not confirm the new target branch", app.ErrPullRequestUnavailable)
	}
	return updated, nil
}

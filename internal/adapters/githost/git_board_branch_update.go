package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func (c CLI) UpdateGitBoardBranch(ctx context.Context, dir string, repo appgithost.HostedRepository, number int64, input appgithost.GitBoardBranchUpdate) error {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	const kind = appgithost.GitBoardPullRequests
	cli, endpoint := boardItemEndpoint(repo, kind, number)
	if cli == "" {
		return appgithost.ErrInvalidGitBoard
	}
	permissions := c.boardPermissions(ctx, dir, repo, kind, number)
	lookup := endpoint
	if cli == "glab" {
		lookup += "?include_rebase_in_progress=true"
	}
	record, err := readBoardRecord(ctx, c.activityReader(dir, cli, repo.Host), cli, lookup, kind, number)
	if err != nil {
		return err
	}
	item := record.item(repo, kind)
	if item.State != "open" || item.Draft || item.Head == "" || item.Head != input.Head || item.BaseBranch != input.BaseBranch {
		return appgithost.ErrGitBoardChanged
	}
	if !permissions.UpdateBranch {
		return appgithost.ErrGitBoardDenied
	}
	if cli == "gh" {
		if record.NodeID == "" {
			return fmt.Errorf("%w: GitHub did not include the pull request ID", app.ErrPullRequestUnavailable)
		}
		return updateGitHubBoardBranch(c.postReview(ctx, dir, cli, repo.Host), record.NodeID, input)
	}
	if record.RebaseInProgress {
		return nil
	}
	send := c.activityWrite
	if send == nil {
		send = sendAPI
	}
	// GitLab does not take an expected head for rebase, so the MR was read immediately before enqueueing.
	status, _, err := send(ctx, dir, cli, repo.Host, http.MethodPut, endpoint+"/rebase", []byte("{}"))
	if err == nil && status == http.StatusAccepted {
		return nil
	}
	return boardBranchUpdateFailure(status)
}

func updateGitHubBoardBranch(post postReview, nodeID string, input appgithost.GitBoardBranchUpdate) error {
	const query = `mutation BoardBranchUpdate($input: UpdatePullRequestBranchInput!) {
		updatePullRequestBranch(input: $input) { pullRequest { id } }
	}`
	method := "MERGE"
	if input.Method == "rebase" {
		method = "REBASE"
	}
	variables := map[string]any{"input": map[string]string{"pullRequestId": nodeID, "expectedHeadOid": input.Head, "updateMethod": method}}
	status, raw, err := post("graphql", map[string]any{"query": query, "variables": variables})
	if status == http.StatusConflict || status == http.StatusPreconditionFailed {
		return appgithost.ErrGitBoardChanged
	}
	if err == nil && status == http.StatusOK {
		var response struct {
			Errors []struct{ Type string }
			Data   struct {
				UpdatePullRequestBranch struct {
					PullRequest struct{ ID string }
				}
			}
		}
		if json.Unmarshal([]byte(raw), &response) == nil {
			for _, fault := range response.Errors {
				if fault.Type == "FORBIDDEN" || fault.Type == "NOT_FOUND" {
					return appgithost.ErrGitBoardDenied
				}
			}
			if len(response.Errors) > 0 {
				return boardBranchUpdateFailure(http.StatusUnprocessableEntity)
			}
			if response.Data.UpdatePullRequestBranch.PullRequest.ID == nodeID {
				return nil
			}
		}
	}
	return boardBranchUpdateFailure(status)
}

func boardBranchUpdateFailure(status int) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return appgithost.ErrGitBoardDenied
	case http.StatusBadRequest, http.StatusMethodNotAllowed, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusTooManyRequests:
		return fmt.Errorf("%w: the Git host rejected the branch update. Refresh the preview before retrying", appgithost.ErrGitBoardBranchUpdateBlocked)
	default:
		return fmt.Errorf("%w: the Git host could not confirm the branch update. Refresh the preview before retrying", app.ErrPullRequestUnavailable)
	}
}

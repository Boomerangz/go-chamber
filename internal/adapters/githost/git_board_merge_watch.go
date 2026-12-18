package githost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func (c CLI) ReadGitBoardMergeWatch(ctx context.Context, watch appgithost.GitBoardMergeWatch) (appgithost.GitBoardMergeWatchStatus, error) {
	const query = `query BoardMergeWatch($owner: String!, $name: String!, $number: Int!) {
		repository(owner: $owner, name: $name) {
			pullRequest(number: $number) { number state isInMergeQueue autoMergeRequest { enabledAt } }
		}
	}`
	owner, name, _ := strings.Cut(watch.Repository, "/")
	dir := watch.Directory
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		// The authenticated GitHub query does not need a local checkout.
		dir = ""
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	post := c.postReview(ctx, dir, "gh", "github.com")
	status, raw, err := post("graphql", map[string]any{"query": query, "variables": map[string]any{
		"owner": owner, "name": name, "number": watch.Number,
	}})
	var data struct {
		Errors []json.RawMessage
		Data   struct {
			Repository struct {
				PullRequest struct {
					Number           int64
					State            string
					IsInMergeQueue   bool
					AutoMergeRequest *struct{ EnabledAt string }
				}
			}
		}
	}
	if err != nil || status != http.StatusOK || json.Unmarshal([]byte(raw), &data) != nil || len(data.Errors) != 0 {
		return appgithost.GitBoardMergeWatchStatus{}, fmt.Errorf("%w: GitHub merge status unavailable", app.ErrPullRequestUnavailable)
	}
	pr := data.Data.Repository.PullRequest
	if pr.Number != watch.Number {
		return appgithost.GitBoardMergeWatchStatus{}, fmt.Errorf("%w: GitHub did not return this pull request", app.ErrPullRequestUnavailable)
	}
	return appgithost.GitBoardMergeWatchStatus{State: strings.ToLower(pr.State), Pending: pr.IsInMergeQueue || pr.AutoMergeRequest != nil}, nil
}

package githost

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

const gitHubBoardChecksQuery = `query BoardChecks($owner: String!, $name: String!, $number: Int!, $after: String) {
	repository(owner: $owner, name: $name) {
		pullRequest(number: $number) {
			commits(last: 1) {
				nodes { commit { oid statusCheckRollup {
					state
					contexts(first: 100, after: $after) {
						totalCount
						pageInfo { hasNextPage endCursor }
						nodes {
							__typename
							... on CheckRun { name status conclusion detailsUrl }
							... on StatusContext { context state targetUrl }
						}
					}
				} } }
			}
		}
	}
}`

type gitLabBoardPipeline struct {
	ID        int64  `json:"id"`
	ProjectID int64  `json:"project_id"`
	SHA       string `json:"sha"`
	Ref       string `json:"ref"`
	Status    string `json:"status"`
	URL       string `json:"web_url"`
}

type gitHubCheckCommit struct {
	OID               string
	StatusCheckRollup *struct {
		State    string
		Contexts struct {
			TotalCount int
			PageInfo   struct {
				HasNextPage bool
				EndCursor   string
			}
			Nodes []struct {
				Type                                 string `json:"__typename"`
				Name, Status, Conclusion, DetailsURL string
				Context, State, TargetURL            string
			}
		}
	}
}

func (c CLI) boardChecks(ctx context.Context, dir string, repo appgithost.HostedRepository, item appgithost.GitBoardItem, pipeline *gitLabBoardPipeline) *appgithost.GitBoardChecks {
	result := &appgithost.GitBoardChecks{Items: []appgithost.GitBoardCheck{}}
	if item.Head == "" {
		result.Unavailable = true
		return result
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if repo.Host == "github.com" {
		owner, name, _ := strings.Cut(repo.Repository, "/")
		variables := map[string]any{"owner": owner, "name": name, "number": item.Number}
		readGitHubBoardChecks(c.postReview(ctx, dir, "gh", repo.Host), item.Head, variables, result)
	} else {
		readGitLabBoardChecks(ctx, c.activityReader(dir, "glab", repo.Host), item, pipeline, result)
	}
	return result
}

func readGitHubBoardChecks(post postReview, head string, variables map[string]any, result *appgithost.GitBoardChecks) {
	var cursor string
	for {
		status, raw, err := post("graphql", map[string]any{"query": gitHubBoardChecksQuery, "variables": variables})
		commit := decodeGitHubCheckCommit(raw)
		if err != nil || status != http.StatusOK || commit == nil {
			result.Unavailable, result.Incomplete = cursor == "", cursor != ""
			return
		}
		if !strings.EqualFold(commit.OID, head) {
			*result = appgithost.GitBoardChecks{Items: []appgithost.GitBoardCheck{}, Unavailable: true}
			return
		}
		rollup := commit.StatusCheckRollup
		if rollup == nil {
			result.Incomplete = cursor != ""
			return
		}
		result.Status = boardCheckStatus(rollup.State)
		for _, entry := range rollup.Contexts.Nodes {
			switch entry.Type {
			case "CheckRun":
				if entry.Name != "" {
					result.Items = append(result.Items, appgithost.GitBoardCheck{Name: entry.Name, Status: boardCheckStatus(cmp.Or(entry.Conclusion, entry.Status)), URL: checkLink(entry.DetailsURL)})
				}
			case "StatusContext":
				if entry.Context != "" {
					result.Items = append(result.Items, appgithost.GitBoardCheck{Name: entry.Context, Status: boardCheckStatus(entry.State), URL: checkLink(entry.TargetURL)})
				}
			}
		}
		page := rollup.Contexts.PageInfo
		if !page.HasNextPage || page.EndCursor == "" || page.EndCursor == cursor {
			result.Incomplete = page.HasNextPage || rollup.Contexts.TotalCount > len(result.Items)
			return
		}
		cursor = page.EndCursor
		variables["after"] = cursor
	}
}

func decodeGitHubCheckCommit(raw string) *gitHubCheckCommit {
	var payload struct {
		Errors []json.RawMessage
		Data   struct {
			Repository struct {
				PullRequest struct {
					Commits struct {
						Nodes []struct {
							Commit gitHubCheckCommit
						}
					}
				}
			}
		}
	}
	if json.Unmarshal([]byte(raw), &payload) != nil || len(payload.Errors) > 0 {
		return nil
	}
	nodes := payload.Data.Repository.PullRequest.Commits.Nodes
	if len(nodes) != 1 {
		return nil
	}
	return &nodes[0].Commit
}

func readGitLabBoardChecks(ctx context.Context, read activityReader, item appgithost.GitBoardItem, pipeline *gitLabBoardPipeline, result *appgithost.GitBoardChecks) {
	if pipeline == nil {
		return
	}
	// Merged-results and merge-train pipelines deliberately run a synthetic commit.
	mergeRef := fmt.Sprintf("refs/merge-requests/%d/", item.Number)
	mergeResult := pipeline.Ref == mergeRef+"merge" || pipeline.Ref == mergeRef+"train"
	if !isCommit(pipeline.SHA) || (!mergeResult && !strings.EqualFold(pipeline.SHA, item.Head)) {
		result.Unavailable = true
		return
	}
	result.Status = boardCheckStatus(pipeline.Status)
	result.URL = checkLink(pipeline.URL)
	if pipeline.ID < 1 || pipeline.ProjectID < 1 {
		result.Incomplete = true
		return
	}
	const pageSize = 100
	path := fmt.Sprintf("projects/%d/pipelines/%d/jobs?", pipeline.ProjectID, pipeline.ID)
	for page := 1; ; page++ {
		var jobs []struct {
			Name   string
			Status string
			URL    string `json:"web_url"`
		}
		if err := read(ctx, fmt.Sprintf("%spage=%d&per_page=%d", path, page, pageSize), &jobs); err != nil {
			result.Incomplete = true
			return
		}
		for _, job := range jobs {
			if job.Name != "" {
				result.Items = append(result.Items, appgithost.GitBoardCheck{Name: job.Name, Status: boardCheckStatus(job.Status), URL: checkLink(job.URL)})
			}
		}
		if len(jobs) < pageSize {
			return
		}
	}
}

func boardCheckStatus(raw string) string {
	switch strings.ToLower(raw) {
	case "success":
		return "success"
	case "failure", "failed", "timed_out", "error", "startup_failure":
		return "failure"
	case "in_progress", "running", "canceling":
		return "running"
	case "pending", "expected", "queued", "requested", "waiting", "created", "preparing", "waiting_for_resource", "scheduled":
		return "pending"
	case "canceled", "cancelled":
		return "canceled"
	case "action_required", "manual":
		return "action-required"
	case "skipped", "neutral", "stale":
		return strings.ToLower(raw)
	default:
		return "unknown"
	}
}

func checkLink(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return ""
	}
	return parsed.String()
}

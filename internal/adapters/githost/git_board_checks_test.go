package githost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestGitHubBoardChecksFollowThePreviewedHead(t *testing.T) {
	head := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, oid, rollup string
		unavailable       bool
		count             int
	}{
		{"checks and commit statuses", head, `{"state":"PENDING","contexts":{"totalCount":143,"nodes":[
			{"__typename":"CheckRun","name":"build","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://github.com/acme/service/actions/runs/1"},
			{"__typename":"CheckRun","name":"test","status":"IN_PROGRESS","detailsUrl":"javascript:alert(1)"},
			{"__typename":"StatusContext","context":"external/qa","state":"FAILURE","targetUrl":"https://ci.example.com/runs/7"}]}}`, false, 3},
		{"head moved", strings.Repeat("b", 40), `{"state":"SUCCESS","contexts":{"totalCount":0}}`, true, 0},
		{"no checks", head, "null", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := CLI{
				read: func(_ context.Context, _, _, _, path string, _ ...string) (string, error) {
					if path != "repos/acme/service/pulls/17" {
						return "", errors.New("unexpected endpoint " + path)
					}
					return fmt.Sprintf(`{"number":17,"title":"PR preview","head":{"sha":%q}}`, head), nil
				},
				write: func(_ context.Context, _, cli, host, endpoint string, payload []byte) (int, string, error) {
					var input struct {
						Query     string
						Variables struct {
							Owner, Name string
							Number      int
						}
					}
					if err := json.Unmarshal(payload, &input); err != nil {
						return 0, "", err
					}
					if strings.Contains(input.Query, "query BoardPermissions") {
						return 200, `{"data":{"project":{"item":{"edit":true}}}}`, nil
					}
					if cli != "gh" || host != "github.com" || endpoint != "graphql" || input.Variables.Owner != "acme" ||
						input.Variables.Name != "service" || input.Variables.Number != 17 || !strings.Contains(input.Query, "statusCheckRollup") {
						return 0, "", fmt.Errorf("unexpected checks query %s", input.Query)
					}
					return 200, fmt.Sprintf(`{"data":{"repository":{"pullRequest":{"commits":{"nodes":[{"commit":{"oid":%q,"statusCheckRollup":%s}}]}}}}}`, tc.oid, tc.rollup), nil
				},
			}
			repo := appgithost.HostedRepository{Host: "github.com", Repository: "acme/service", URL: "https://github.com/acme/service"}
			detail, err := cli.ReadGitBoardItem(t.Context(), "/repo", repo, appgithost.GitBoardPullRequests, 17)
			checks := detail.Checks
			if err != nil || !detail.Permissions.Edit || checks == nil || checks.Unavailable != tc.unavailable || len(checks.Items) != tc.count {
				t.Fatalf("detail %+v, checks %+v, error %v", detail, checks, err)
			}
			if tc.count > 0 && (checks.Status != "pending" || !checks.Incomplete || checks.Items[0].Status != "success" ||
				checks.Items[1].Status != "running" || checks.Items[1].URL != "" || checks.Items[2].Status != "failure" ||
				checks.Items[2].URL != "https://ci.example.com/runs/7") {
				t.Fatalf("bad checks %+v", checks)
			}
		})
	}
}

func TestGitHubBoardChecksReadsAllPagesAndDiscardsResultsAfterAPush(t *testing.T) {
	head := strings.Repeat("a", 40)
	for _, moved := range []bool{false, true} {
		t.Run(fmt.Sprintf("head moved=%t", moved), func(t *testing.T) {
			calls := 0
			cli := CLI{write: func(_ context.Context, _, _, _, _ string, payload []byte) (int, string, error) {
				calls++
				switch calls {
				case 1:
					return 200, fmt.Sprintf(`{"data":{"repository":{"pullRequest":{"commits":{"nodes":[{"commit":{"oid":%q,
						"statusCheckRollup":{"state":"PENDING","contexts":{"totalCount":2,"pageInfo":{"hasNextPage":true,"endCursor":"next"},
						"nodes":[{"__typename":"CheckRun","name":"build","status":"IN_PROGRESS"}]}}}}]}}}}}`, head), nil
				case 2:
					if !strings.Contains(string(payload), `"after":"next"`) {
						return 0, "", errors.New("missing continuation cursor")
					}
					oid := head
					if moved {
						oid = strings.Repeat("b", 40)
					}
					return 200, fmt.Sprintf(`{"data":{"repository":{"pullRequest":{"commits":{"nodes":[{"commit":{"oid":%q,
						"statusCheckRollup":{"state":"PENDING","contexts":{"totalCount":2,"pageInfo":{"hasNextPage":false},
						"nodes":[{"__typename":"StatusContext","context":"lint","state":"SUCCESS"}]}}}}]}}}}}`, oid), nil
				default:
					return 0, "", errors.New("too many pages")
				}
			}}
			repo := appgithost.HostedRepository{Host: "github.com", Repository: "acme/service"}
			checks := cli.boardChecks(t.Context(), "/repo", repo, appgithost.GitBoardItem{Number: 17, Head: head}, nil)
			if calls != 2 || checks.Unavailable != moved || checks.Incomplete {
				t.Fatalf("calls %d, checks %+v", calls, checks)
			}
			if moved && (len(checks.Items) != 0 || checks.Status != "") {
				t.Fatalf("mixed revisions %+v", checks)
			}
			if !moved && (len(checks.Items) != 2 || checks.Items[1].Name != "lint") {
				t.Fatalf("missing checks %+v", checks)
			}
		})
	}
}

func TestGitLabBoardChecksUseTheMRHeadPipelineAndItsProject(t *testing.T) {
	head := strings.Repeat("a", 40)
	merge := strings.Repeat("b", 40)
	for _, tc := range []struct {
		name, pipelineHead, ref string
		failJobs, stale         bool
	}{
		{name: "branch pipeline in a fork", pipelineHead: head, ref: "topic"},
		{name: "merged results commit", pipelineHead: merge, ref: "refs/merge-requests/17/merge"},
		{name: "old branch pipeline", pipelineHead: merge, ref: "topic", stale: true},
		{name: "pipeline readable but jobs denied", pipelineHead: head, ref: "topic", failJobs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := CLI{
				read: func(_ context.Context, _, _, _, path string, _ ...string) (string, error) {
					switch path {
					case "projects/acme%2Fgroup%2Fservice/merge_requests/17":
						return fmt.Sprintf(`{"iid":17,"title":"MR preview","sha":%q,"head_pipeline":{
							"id":37,"project_id":92,"sha":%q,"ref":%q,"status":"failed","web_url":"https://gitlab.com/alice/service/-/pipelines/37"}}`, head, tc.pipelineHead, tc.ref), nil
					case "projects/92/pipelines/37/jobs?page=1&per_page=100":
						if !tc.stale && !tc.failJobs {
							return `[{"id":3,"name":"lint","status":"failed","web_url":"https://gitlab.com/alice/service/-/jobs/3"},
								{"id":2,"name":"deploy","status":"manual"},{"id":1,"name":"build","status":"success"}]`, nil
						}
					}
					return "", errors.New("unavailable endpoint " + path)
				},
				write: func(context.Context, string, string, string, string, []byte) (int, string, error) {
					return 200, `{"data":{"project":{"item":{"userPermissions":{"edit":true}}}}}`, nil
				},
			}
			repo := appgithost.HostedRepository{Host: "gitlab.com", Repository: "acme/group/service", URL: "https://gitlab.com/acme/group/service"}
			detail, err := cli.ReadGitBoardItem(t.Context(), "/repo", repo, appgithost.GitBoardPullRequests, 17)
			checks := detail.Checks
			if err != nil || !detail.Permissions.Edit || checks == nil || checks.Unavailable != tc.stale {
				t.Fatalf("detail %+v, checks %+v, error %v", detail, checks, err)
			}
			if tc.stale {
				if checks.URL != "" || checks.Status != "" || len(checks.Items) != 0 {
					t.Fatalf("stale checks %+v", checks)
				}
				return
			}
			if checks.Status != "failure" || checks.URL != "https://gitlab.com/alice/service/-/pipelines/37" || checks.Incomplete != tc.failJobs {
				t.Fatalf("pipeline checks %+v", checks)
			}
			if !tc.failJobs && (len(checks.Items) != 3 || checks.Items[0].Status != "failure" || checks.Items[1].Status != "action-required" ||
				checks.Items[2].Status != "success") {
				t.Fatalf("pipeline jobs %+v", checks.Items)
			}
		})
	}
}

func TestGitLabBoardCheckPagesDoNotReuseMissingFields(t *testing.T) {
	head := strings.Repeat("a", 40)
	firstPage := strings.Repeat(`{"name":"build","status":"success","web_url":"https://gitlab.com/acme/service/-/jobs/1"},`, 100)
	firstPage = "[" + strings.TrimSuffix(firstPage, ",") + "]"
	calls := 0
	read := func(_ context.Context, path string, dest any) error {
		calls++
		switch path {
		case "projects/92/pipelines/37/jobs?page=1&per_page=100":
			return json.Unmarshal([]byte(firstPage), dest)
		case "projects/92/pipelines/37/jobs?page=2&per_page=100":
			return json.Unmarshal([]byte(`[{"name":"external","status":"pending"}]`), dest)
		default:
			return fmt.Errorf("unexpected endpoint %s", path)
		}
	}
	var result appgithost.GitBoardChecks
	readGitLabBoardChecks(t.Context(), read, appgithost.GitBoardItem{Head: head}, &gitLabBoardPipeline{ID: 37, ProjectID: 92, SHA: head}, &result)
	if calls != 2 || result.Incomplete || len(result.Items) != 101 {
		t.Fatalf("expected two complete pages, got %d calls and %d items", calls, len(result.Items))
	}
	last := result.Items[100]
	if last.Name != "external" || last.Status != "pending" || last.URL != "" {
		t.Fatalf("unexpected job %+v", last)
	}
}

package githost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestBoardStartsBranchUpdateWithTheHostSpecificPreconditions(t *testing.T) {
	head := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, host, method, requestedHead string
		status                            int
		draft, denied, alreadyRebasing    bool
		want                              error
	}{
		{name: "github merges base into head", host: "github.com", method: "update", status: 200},
		{name: "github rebases head", host: "github.com", method: "rebase", status: 200},
		{name: "gitlab enqueues rebase", host: "gitlab.com", method: "rebase", status: 202},
		{name: "gitlab rebase already queued", host: "gitlab.com", method: "rebase", alreadyRebasing: true},
		{name: "draft cannot be updated", host: "github.com", method: "update", draft: true, want: appgithost.ErrGitBoardChanged},
		{name: "stale preview never writes", host: "gitlab.com", method: "rebase", requestedHead: strings.Repeat("b", 40), want: appgithost.ErrGitBoardChanged},
		{name: "source push refused", host: "gitlab.com", method: "rebase", denied: true, want: appgithost.ErrGitBoardDenied},
		{name: "gitlab queue refused", host: "gitlab.com", method: "rebase", status: 409, want: appgithost.ErrGitBoardBranchUpdateBlocked},
		{name: "github mutation rejected", host: "github.com", method: "update", status: 422, want: appgithost.ErrGitBoardBranchUpdateBlocked},
		{name: "github mutation could not be confirmed", host: "github.com", method: "update", status: 503, want: app.ErrPullRequestUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			github := tc.host == "github.com"
			repo := appgithost.HostedRepository{Host: tc.host, Repository: "acme/service"}
			endpoint := "projects/acme%2Fservice/merge_requests/17?include_rebase_in_progress=true"
			if github {
				endpoint = "repos/acme/service/pulls/17"
			}
			writes := 0
			cli := CLI{
				read: func(_ context.Context, _, _, _, path string, _ ...string) (string, error) {
					if path != endpoint {
						t.Fatalf("unexpected endpoint %q", path)
					}
					return fmt.Sprintf(`{"number":17,"iid":17,"node_id":"PR_17","state":"open","draft":%t,"head":{"sha":%q},
						"base":{"ref":"main"},"sha":%q,"target_branch":"main","rebase_in_progress":%t}`, tc.draft, head, head, tc.alreadyRebasing), nil
				},
				write: func(_ context.Context, _, _, _, path string, body []byte) (int, string, error) {
					if path == "graphql" && strings.Contains(string(body), "query BoardPermissions") {
						if github && strings.Contains(string(body), "viewerCanUpdateBranch") {
							return 200, fmt.Sprintf(`{"data":{"project":{"item":{"updateBranch":%t}}}}`, !tc.denied), nil
						}
						if !github && strings.Contains(string(body), "pushToSourceBranch") {
							return 200, fmt.Sprintf(`{"data":{"project":{"item":{"userPermissions":{"updateBranch":%t}}}}}`, !tc.denied), nil
						}
						t.Fatalf("permission query %s", body)
					}
					writes++
					if !github || tc.status == 0 || path != "graphql" || !strings.Contains(string(body), "updatePullRequestBranch(") {
						t.Fatalf("unexpected mutate %s %s", path, body)
					}
					var request struct {
						Variables struct{ Input map[string]any }
					}
					method := "MERGE"
					if tc.method == "rebase" {
						method = "REBASE"
					}
					want := map[string]any{"pullRequestId": "PR_17", "expectedHeadOid": head, "updateMethod": method}
					if err := json.Unmarshal(body, &request); err != nil || !reflect.DeepEqual(request.Variables.Input, want) {
						t.Fatalf("mutation payload %s", body)
					}
					if tc.status != 200 {
						return tc.status, "", errors.New("host error")
					}
					return 200, `{"data":{"updatePullRequestBranch":{"pullRequest":{"id":"PR_17"}}}}`, nil
				},
				activityWrite: func(_ context.Context, _, _, _, verb, path string, body []byte) (int, string, error) {
					writes++
					if github || tc.status == 0 || verb != "PUT" || path != "projects/acme%2Fservice/merge_requests/17/rebase" || string(body) != "{}" {
						t.Fatalf("unexpected enqueue %s %s %s", verb, path, body)
					}
					return tc.status, `{"rebase_in_progress":true}`, nil
				},
			}
			requestHead := tc.requestedHead
			if requestHead == "" {
				requestHead = head
			}
			err := cli.UpdateGitBoardBranch(t.Context(), "/repo", repo, 17, appgithost.GitBoardBranchUpdate{Method: tc.method, Head: requestHead, BaseBranch: "main"})
			expectedWrites := 0
			if tc.status != 0 {
				expectedWrites = 1
			}
			if !errors.Is(err, tc.want) || writes != expectedWrites {
				t.Fatalf("branch update %v, writes %d, want %v", err, writes, tc.want)
			}
		})
	}
}

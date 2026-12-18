package githost

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestBoardUpdatesUseTheHostsSpecificFields(t *testing.T) {
	const github = "github.com"
	const gitlab = "gitlab.com"
	for _, tc := range []struct {
		name, host, endpoint, method string
		kind                         appgithost.GitBoardKind
		change                       appgithost.GitBoardUpdate
		before, after                string
		payload                      map[string]any
	}{
		{"github issue close", github, "repos/acme/service/issues/17", "PATCH", appgithost.GitBoardIssues,
			appgithost.GitBoardUpdate{Action: "close", Reason: "not_planned"}, `{"number":17,"state":"open"}`, `{"number":17,"state":"closed","state_reason":"not_planned"}`,
			map[string]any{"state": "closed", "state_reason": "not_planned"}},
		{"github pull edit", github, "repos/acme/service/pulls/17", "PATCH", appgithost.GitBoardPullRequests,
			appgithost.GitBoardUpdate{Action: "edit", Title: "New title", Body: ""}, `{"number":17,"title":"Previous","body":"Text","state":"open"}`,
			`{"number":17,"title":"New title","body":"","state":"open"}`, map[string]any{"title": "New title", "body": ""}},
		{"gitlab issue reopen", gitlab, "projects/acme%2Fservice/issues/17", "PUT", appgithost.GitBoardIssues,
			appgithost.GitBoardUpdate{Action: "reopen"}, `{"iid":17,"state":"closed"}`, `{"iid":17,"state":"opened"}`, map[string]any{"state_event": "reopen"}},
		{"gitlab merge edit", gitlab, "projects/acme%2Fservice/merge_requests/17", "PUT", appgithost.GitBoardPullRequests,
			appgithost.GitBoardUpdate{Action: "edit", Title: "New title", Body: "**Text**"}, `{"iid":17,"title":"Previous","description":"Text","state":"opened","lock_version":4}`,
			`{"iid":17,"title":"New title","description":"**Text**","state":"opened"}`, map[string]any{"title": "New title", "description": "**Text**", "lock_version": float64(4)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := appgithost.HostedRepository{Host: tc.host, Repository: "acme/service"}
			writes := 0
			cli := CLI{
				read: func(_ context.Context, dir, _, host, endpoint string, _ ...string) (string, error) {
					if dir != "/repo" || host != tc.host || endpoint != tc.endpoint {
						t.Fatalf("unexpected read %s %s %s", dir, host, endpoint)
					}
					return tc.before, nil
				},
				activityWrite: func(_ context.Context, dir, _, host, method, endpoint string, body []byte) (int, string, error) {
					writes++
					var payload map[string]any
					if err := json.Unmarshal(body, &payload); err != nil || !reflect.DeepEqual(payload, tc.payload) || dir != "/repo" || host != tc.host || method != tc.method || endpoint != tc.endpoint {
						t.Fatalf("unexpected update %s %s %s %s: %s", dir, host, method, endpoint, body)
					}
					return 200, tc.after, nil
				},
			}
			if tc.change.Action == "edit" {
				tc.change.Revision = (appgithost.GitBoardItem{Title: "Previous", Body: "Text"}).TextRevision()
			}
			item, err := cli.UpdateGitBoardItem(t.Context(), "/repo", repo, tc.kind, 17, tc.change)
			if err != nil || writes != 1 || item.Number != 17 || item.Kind != tc.kind || item.State == "opened" {
				t.Fatalf("update returned %+v, %v (%d writes)", item, err, writes)
			}
		})
	}
}

func TestBoardRefusesToOverwriteRemoteEditsOrChangeTheWrongItem(t *testing.T) {
	for _, tc := range []struct {
		name, record string
		change       appgithost.GitBoardUpdate
		want         error
	}{
		{"stale edit", `{"number":17,"title":"Concurrent edit","state":"open"}`,
			appgithost.GitBoardUpdate{Action: "edit", Title: "New title", Revision: (appgithost.GitBoardItem{Title: "Original"}).TextRevision()}, appgithost.ErrGitBoardChanged},
		{"moved state", `{"number":17,"state":"closed"}`, appgithost.GitBoardUpdate{Action: "close", Reason: "completed"}, appgithost.ErrGitBoardChanged},
		{"pull on issue endpoint", `{"number":17,"state":"open","pull_request":{}}`, appgithost.GitBoardUpdate{Action: "close", Reason: "completed"}, appgithost.ErrInvalidGitBoard},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := CLI{read: func(context.Context, string, string, string, string, ...string) (string, error) {
				return tc.record, nil
			},
				activityWrite: func(context.Context, string, string, string, string, string, []byte) (int, string, error) {
					t.Fatal("stale or invalid changes must not be sent")
					return 0, "", nil
				}}
			_, err := cli.UpdateGitBoardItem(t.Context(), "/repo", appgithost.HostedRepository{Host: "github.com", Repository: "acme/service"}, appgithost.GitBoardIssues, 17, tc.change)
			if !errors.Is(err, tc.want) {
				t.Fatalf("update error %v, want %v", err, tc.want)
			}
		})
	}
}

func TestBoardReportsWhenTheHostLeavesTheStateUnchanged(t *testing.T) {
	const unchanged = `{"iid":17,"state":"closed"}`
	cli := CLI{
		read: func(context.Context, string, string, string, string, ...string) (string, error) {
			return unchanged, nil
		},
		activityWrite: func(context.Context, string, string, string, string, string, []byte) (int, string, error) {
			return 200, unchanged, nil
		},
	}
	_, err := cli.UpdateGitBoardItem(t.Context(), "/repo", appgithost.HostedRepository{Host: "gitlab.com", Repository: "acme/service"}, appgithost.GitBoardIssues, 17,
		appgithost.GitBoardUpdate{Action: "reopen"})
	if !errors.Is(err, appgithost.ErrGitBoardDenied) {
		t.Fatalf("unchanged state error %v, want host rejection", err)
	}
}

func TestBoardUsesItemPermissionsFromTheHost(t *testing.T) {
	for _, tc := range []struct {
		name, host, selector, field, response string
		kind                                  appgithost.GitBoardKind
		want                                  appgithost.GitBoardPermissions
	}{
		{"github pull", "github.com", "pullRequest(number:", "viewerCanUpdate", `{"data":{"project":{"item":{"edit":true,"close":false,"reopen":true}}}}`,
			appgithost.GitBoardPullRequests, appgithost.GitBoardPermissions{Edit: true, Reopen: true}},
		{"gitlab issue", "gitlab.com", "issue(iid:", "reopenIssue", `{"data":{"project":{"item":{"userPermissions":{"edit":true,"close":true,"reopen":false}}}}}`,
			appgithost.GitBoardIssues, appgithost.GitBoardPermissions{Edit: true, Close: true}},
		{"missing permissions", "gitlab.com", "mergeRequest(iid:", "updateMergeRequest", `{"errors":[{"message":"not allowed"}]}`,
			appgithost.GitBoardPullRequests, appgithost.GitBoardPermissions{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := CLI{write: func(_ context.Context, dir, _, host, endpoint string, body []byte) (int, string, error) {
				if dir != "/repo" || host != tc.host || endpoint != "graphql" || !strings.Contains(string(body), tc.selector) || !strings.Contains(string(body), tc.field) {
					t.Fatalf("unexpected permission query %s %s %s: %s", dir, host, endpoint, body)
				}
				return 200, tc.response, nil
			}}
			if got := cli.boardPermissions(t.Context(), "/repo", appgithost.HostedRepository{Host: tc.host, Repository: "acme/service"}, tc.kind, 17); got != tc.want {
				t.Fatalf("permissions %+v, want %+v", got, tc.want)
			}
		})
	}
}

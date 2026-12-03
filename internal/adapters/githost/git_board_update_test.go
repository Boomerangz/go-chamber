package githost

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestBoardUpdatesUseTheHostsSpecificFields(t *testing.T) {
	const github = "github.com"
	const gitlab = "gitlab.com"
	for _, tc := range []struct {
		name, host, endpoint, method string
		kind                         app.GitBoardKind
		change                       app.GitBoardUpdate
		before, after                string
		payload                      map[string]any
	}{
		{"github issue close", github, "repos/acme/service/issues/17", "PATCH", app.GitBoardIssues,
			app.GitBoardUpdate{Action: "close", Reason: "not_planned"}, `{"number":17,"state":"open"}`, `{"number":17,"state":"closed","state_reason":"not_planned"}`,
			map[string]any{"state": "closed", "state_reason": "not_planned"}},
		{"github pull edit", github, "repos/acme/service/pulls/17", "PATCH", app.GitBoardPullRequests,
			app.GitBoardUpdate{Action: "edit", Title: "New title", Body: ""}, `{"number":17,"title":"Previous","body":"Text","state":"open"}`,
			`{"number":17,"title":"New title","body":"","state":"open"}`, map[string]any{"title": "New title", "body": ""}},
		{"gitlab issue reopen", gitlab, "projects/acme%2Fservice/issues/17", "PUT", app.GitBoardIssues,
			app.GitBoardUpdate{Action: "reopen"}, `{"iid":17,"state":"closed"}`, `{"iid":17,"state":"opened"}`, map[string]any{"state_event": "reopen"}},
		{"gitlab merge edit", gitlab, "projects/acme%2Fservice/merge_requests/17", "PUT", app.GitBoardPullRequests,
			app.GitBoardUpdate{Action: "edit", Title: "New title", Body: "**Text**"}, `{"iid":17,"title":"Previous","description":"Text","state":"opened","lock_version":4}`,
			`{"iid":17,"title":"New title","description":"**Text**","state":"opened"}`, map[string]any{"title": "New title", "description": "**Text**", "lock_version": float64(4)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := app.HostedRepository{Host: tc.host, Repository: "acme/service"}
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
				tc.change.Revision = (app.GitBoardItem{Title: "Previous", Body: "Text"}).TextRevision()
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
		change       app.GitBoardUpdate
		want         error
	}{
		{"stale edit", `{"number":17,"title":"Concurrent edit","state":"open"}`,
			app.GitBoardUpdate{Action: "edit", Title: "New title", Revision: (app.GitBoardItem{Title: "Original"}).TextRevision()}, app.ErrGitBoardChanged},
		{"moved state", `{"number":17,"state":"closed"}`, app.GitBoardUpdate{Action: "close", Reason: "completed"}, app.ErrGitBoardChanged},
		{"pull on issue endpoint", `{"number":17,"state":"open","pull_request":{}}`, app.GitBoardUpdate{Action: "close", Reason: "completed"}, app.ErrInvalidGitBoard},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := CLI{read: func(context.Context, string, string, string, string, ...string) (string, error) {
				return tc.record, nil
			},
				activityWrite: func(context.Context, string, string, string, string, string, []byte) (int, string, error) {
					t.Fatal("stale or invalid changes must not be sent")
					return 0, "", nil
				}}
			_, err := cli.UpdateGitBoardItem(t.Context(), "/repo", app.HostedRepository{Host: "github.com", Repository: "acme/service"}, app.GitBoardIssues, 17, tc.change)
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
	_, err := cli.UpdateGitBoardItem(t.Context(), "/repo", app.HostedRepository{Host: "gitlab.com", Repository: "acme/service"}, app.GitBoardIssues, 17,
		app.GitBoardUpdate{Action: "reopen"})
	if !errors.Is(err, app.ErrGitBoardDenied) {
		t.Fatalf("unchanged state error %v, want host rejection", err)
	}
}

func TestBoardUsesItemPermissionsFromTheHost(t *testing.T) {
	for _, tc := range []struct {
		name, host, selector, field, response string
		kind                                  app.GitBoardKind
		want                                  app.GitBoardPermissions
	}{
		{"github pull", "github.com", "pullRequest(number:", "viewerCanUpdate", `{"data":{"project":{"item":{"edit":true,"close":false,"reopen":true}}}}`,
			app.GitBoardPullRequests, app.GitBoardPermissions{Edit: true, Reopen: true}},
		{"gitlab issue", "gitlab.com", "issue(iid:", "reopenIssue", `{"data":{"project":{"item":{"userPermissions":{"edit":true,"close":true,"reopen":false}}}}}`,
			app.GitBoardIssues, app.GitBoardPermissions{Edit: true, Close: true}},
		{"missing permissions", "gitlab.com", "mergeRequest(iid:", "updateMergeRequest", `{"errors":[{"message":"not allowed"}]}`,
			app.GitBoardPullRequests, app.GitBoardPermissions{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := CLI{write: func(_ context.Context, dir, _, host, endpoint string, body []byte) (int, string, error) {
				if dir != "/repo" || host != tc.host || endpoint != "graphql" || !strings.Contains(string(body), tc.selector) || !strings.Contains(string(body), tc.field) {
					t.Fatalf("unexpected permission query %s %s %s: %s", dir, host, endpoint, body)
				}
				return 200, tc.response, nil
			}}
			if got := cli.boardPermissions(t.Context(), "/repo", app.HostedRepository{Host: tc.host, Repository: "acme/service"}, tc.kind, 17); got != tc.want {
				t.Fatalf("permissions %+v, want %+v", got, tc.want)
			}
		})
	}
}

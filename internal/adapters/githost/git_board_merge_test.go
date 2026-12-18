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

func TestBoardMergesOnlyTheConfirmedRevision(t *testing.T) {
	head := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name, host, method, changeHead, changeBase string
		mergeStatus                                int
		noPermission, draft, alreadyMerged         bool
		confirmedAfterWrite                        bool
		err                                        error
	}{
		{name: "github squash", host: "github.com", method: "squash", mergeStatus: 200},
		{name: "gitlab project policy", host: "gitlab.com", method: "project", mergeStatus: 200},
		{name: "head already changed", host: "github.com", method: "squash", changeHead: strings.Repeat("b", 40), err: appgithost.ErrGitBoardChanged},
		{name: "target branch moved", host: "gitlab.com", method: "project", changeBase: "other", err: appgithost.ErrGitBoardChanged},
		{name: "push races the request", host: "gitlab.com", method: "project", mergeStatus: 409, err: appgithost.ErrGitBoardChanged},
		{name: "github method disabled", host: "github.com", method: "rebase", err: appgithost.ErrGitBoardMergeBlocked},
		{name: "gitlab merge permission denied", host: "gitlab.com", method: "project", noPermission: true, err: appgithost.ErrGitBoardDenied},
		{name: "github merge permission denied", host: "github.com", method: "squash", noPermission: true, err: appgithost.ErrGitBoardDenied},
		{name: "draft", host: "github.com", method: "squash", draft: true, err: appgithost.ErrGitBoardMergeBlocked},
		{name: "merge rules block", host: "github.com", method: "squash", mergeStatus: 405, err: appgithost.ErrGitBoardMergeBlocked},
		{name: "successful request lost its response", host: "github.com", method: "squash", mergeStatus: 503, confirmedAfterWrite: true},
		{name: "outcome still unknown", host: "gitlab.com", method: "project", mergeStatus: 503, err: app.ErrPullRequestUnavailable},
		{name: "already merged", host: "github.com", method: "squash", alreadyMerged: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			github := tc.host == "github.com"
			repo := appgithost.HostedRepository{Host: tc.host, Repository: "acme/service"}
			endpoint := "projects/acme%2Fservice/merge_requests/17"
			if github {
				endpoint = "repos/acme/service/pulls/17"
			}
			record := func(merged bool) string {
				if github {
					state, mergedAt := "open", "null"
					if merged {
						state, mergedAt = "closed", `"2026-12-03T12:00:00Z"`
					}
					return fmt.Sprintf(`{"number":17,"state":%q,"merged_at":%s,"draft":%t,"head":{"sha":%q},"base":{"ref":"main"}}`, state, mergedAt, tc.draft, head)
				}
				state := "opened"
				if merged {
					state = "merged"
				}
				return fmt.Sprintf(`{"iid":17,"state":%q,"sha":%q,"target_branch":"main","user":{"can_merge":%t}}`, state, head, !tc.noPermission)
			}
			writes := 0
			cli := CLI{
				read: func(_ context.Context, _, _, _, path string, _ ...string) (string, error) {
					if path != endpoint {
						t.Fatalf("unexpected read %q", path)
					}
					return record(tc.alreadyMerged || (tc.confirmedAfterWrite && writes == 1)), nil
				},
				write: func(_ context.Context, _, _, _, path string, input []byte) (int, string, error) {
					if !github || path != "graphql" || !strings.Contains(string(input), "mergeCommitAllowed") {
						t.Fatalf("unexpected permissions query %s %s", path, input)
					}
					permission := "WRITE"
					if tc.noPermission {
						permission = "READ"
					}
					return 200, fmt.Sprintf(`{"data":{"project":{"viewerPermission":%q,"mergeCommitAllowed":true,"squashMergeAllowed":true,"item":{}}}}`, permission), nil
				},
				activityWrite: func(_ context.Context, _, _, _, method, path string, input []byte) (int, string, error) {
					writes++
					expected := map[string]any{"sha": head}
					if github {
						expected["merge_method"] = "squash"
					}
					var payload map[string]any
					if err := json.Unmarshal(input, &payload); err != nil || !reflect.DeepEqual(payload, expected) ||
						tc.mergeStatus == 0 || method != "PUT" || path != endpoint+"/merge" {
						t.Fatalf("unexpected merge call %s %s %s", method, path, input)
					}
					if tc.mergeStatus != 200 {
						return tc.mergeStatus, "", errors.New("host rejected or disconnected")
					}
					if github {
						return 200, `{"merged":true}`, nil
					}
					return 200, record(true), nil
				},
			}
			change := appgithost.GitBoardUpdate{Action: "merge", Head: head, BaseBranch: "main", MergeMethod: tc.method}
			if tc.changeHead != "" {
				change.Head = tc.changeHead
			}
			if tc.changeBase != "" {
				change.BaseBranch = tc.changeBase
			}
			item, err := cli.UpdateGitBoardItem(t.Context(), "/repo", repo, appgithost.GitBoardPullRequests, 17, change)
			if !errors.Is(err, tc.err) || (err == nil && (item.State != "merged" || item.Head != head || item.BaseBranch != "main")) {
				t.Fatalf("merge returned %+v, %v, want %v", item, err, tc.err)
			}
			if (tc.mergeStatus > 0 && writes != 1) || (tc.mergeStatus == 0 && writes != 0) {
				t.Fatalf("merge wrote %d times", writes)
			}
		})
	}
}

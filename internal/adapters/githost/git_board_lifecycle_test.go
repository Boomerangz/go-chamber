package githost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestBoardChangesDraftStateThroughTheHost(t *testing.T) {
	for _, host := range []string{"github.com", "gitlab.com"} {
		for _, action := range []string{"draft", "ready"} {
			t.Run(host+"/"+action, func(t *testing.T) {
				repo := appgithost.HostedRepository{Host: host, Repository: "acme/service"}
				wantDraft := action == "draft"
				draft, writes := !wantDraft, 0
				endpoint, mutation := "projects/acme%2Fservice/merge_requests/17", "mergeRequestSetDraft"
				if host == "github.com" {
					endpoint, mutation = "repos/acme/service/pulls/17", "convertPullRequestToDraft"
					if !wantDraft {
						mutation = "markPullRequestReadyForReview"
					}
				}
				cli := CLI{
					read: func(_ context.Context, _, _, _, path string, _ ...string) (string, error) {
						if path != endpoint {
							t.Fatalf("unexpected endpoint %s", path)
						}
						return fmt.Sprintf(`{"number":17,"iid":17,"node_id":"PR_17","state":"open","draft":%t,"title":"Current title"}`, draft), nil
					},
					write: func(_ context.Context, _, _, _, path string, body []byte) (int, string, error) {
						wire := string(body)
						if path == "graphql" && strings.Contains(wire, "query BoardPermissions") {
							if host == "gitlab.com" {
								return 200, `{"data":{"project":{"item":{"userPermissions":{"edit":true}}}}}`, nil
							}
							return 200, `{"data":{"project":{"item":{"edit":true}}}}`, nil
						}
						if path != "graphql" || !strings.Contains(wire, mutation+"(") {
							t.Fatalf("unexpected mutation %s %s", path, body)
						}
						var input struct {
							Variables struct{ Input map[string]any }
						}
						if err := json.Unmarshal(body, &input); err != nil {
							t.Fatal(err)
						}
						expected := map[string]any{"pullRequestId": "PR_17"}
						if host == "gitlab.com" {
							expected = map[string]any{"projectPath": "acme/service", "iid": "17", "draft": wantDraft}
						}
						if !reflect.DeepEqual(input.Variables.Input, expected) {
							t.Fatalf("draft input %+v, want %+v", input.Variables.Input, expected)
						}
						draft, writes = wantDraft, writes+1
						return 200, `{"data":{"result":{}}}`, nil
					},
				}
				for range 2 {
					item, err := cli.UpdateGitBoardItem(t.Context(), "/repo", repo, appgithost.GitBoardPullRequests, 17, appgithost.GitBoardUpdate{Action: action})
					if err != nil || item.Draft != wantDraft || item.Title != "Current title" || writes != 1 {
						t.Fatalf("update %+v, %v, writes %d", item, err, writes)
					}
				}
			})
		}
	}
}

func TestBoardRetargetsOnlyFromThePreviewedBase(t *testing.T) {
	for _, host := range []string{"github.com", "gitlab.com"} {
		t.Run(host, func(t *testing.T) {
			repo := appgithost.HostedRepository{Host: host, Repository: "acme/team"}
			base, writes := "main", 0
			endpoint, method, field := "projects/acme%2Fteam/merge_requests/17", "PUT", "target_branch"
			branchPath := "projects/acme%2Fteam/repository/branches?page=2&per_page=30"
			if host == "github.com" {
				endpoint, method, field = "repos/acme/team/pulls/17", "PATCH", "base"
				branchPath = "repos/acme/team/branches?page=2&per_page=30"
			}
			record := func() string {
				return fmt.Sprintf(`{"number":17,"iid":17,"state":"open","base":{"ref":%q},"target_branch":%q}`, base, base)
			}
			cli := CLI{
				read: func(_ context.Context, _, _, _, path string, _ ...string) (string, error) {
					switch path {
					case endpoint:
						return record(), nil
					case branchPath:
						return `[{"name":"main"},{"name":"release/next"},{"name":"支線"}]`, nil
					default:
						return "", fmt.Errorf("unexpected endpoint %s", path)
					}
				},
				write: func(context.Context, string, string, string, string, []byte) (int, string, error) {
					return 200, `{"data":{"project":{"item":{"edit":true}}}}`, nil
				},
				activityWrite: func(_ context.Context, _, _, _, verb, path string, body []byte) (int, string, error) {
					writes++
					if verb != method || path != endpoint || string(body) != fmt.Sprintf(`{%q:"release/next"}`, field) {
						t.Fatalf("retarget write %s %s %s", verb, path, body)
					}
					base = "release/next"
					return 200, record(), nil
				},
			}
			branches, err := cli.ListGitBoardBranches(t.Context(), "/repo", repo, 17, 2)
			if err != nil || branches.More || !reflect.DeepEqual(branches.Branches, []string{"release/next", "支線"}) {
				t.Fatalf("branches %+v, %v", branches, err)
			}
			change := appgithost.GitBoardUpdate{Action: "retarget", BaseBranch: "old", TargetBranch: "release/next"}
			if _, err := cli.UpdateGitBoardItem(t.Context(), "/repo", repo, appgithost.GitBoardPullRequests, 17, change); !errors.Is(err, appgithost.ErrGitBoardChanged) || writes != 0 {
				t.Fatalf("stale branch: %v, writes %d", err, writes)
			}
			change.BaseBranch = "main"
			for range 2 {
				item, err := cli.UpdateGitBoardItem(t.Context(), "/repo", repo, appgithost.GitBoardPullRequests, 17, change)
				if err != nil || item.BaseBranch != "release/next" || writes != 1 {
					t.Fatalf("update %+v, %v, writes %d", item, err, writes)
				}
			}
		})
	}
}

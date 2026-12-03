package githost

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

func TestGitBoardPeopleUseHostSpecificAddAndRemoveOperations(t *testing.T) {
	for _, tc := range []struct {
		name, host, item, catalog, update, before, after string
		kind                                             app.GitBoardKind
		role                                             app.GitBoardPeopleRole
	}{
		{"GitHub issue", "github.com", "repos/acme/repo/issues/17", "repos/acme/repo/assignees", "repos/acme/repo/issues/17/assignees",
			`{"number":17,"state":"open","assignees":[{"login":"old"},{"login":"concurrent"}]}`,
			`{"number":17,"state":"open","assignees":[{"login":"concurrent"},{"login":"new"}]}`, app.GitBoardIssues, app.GitBoardAssignees},
		{"GitHub pull", "github.com", "repos/acme/repo/pulls/17", "repos/acme/repo/collaborators", "repos/acme/repo/pulls/17/requested_reviewers",
			`{"number":17,"state":"open","user":{"login":"author"},"requested_reviewers":[{"login":"old"},{"login":"concurrent"}]}`,
			`{"number":17,"state":"open","requested_reviewers":[{"login":"concurrent"},{"login":"new"}]}`, app.GitBoardPullRequests, app.GitBoardReviewers},
		{"GitLab issue", "gitlab.com", "projects/acme%2Frepo/issues/17", "projects/acme%2Frepo/users", "issueSetAssignees",
			`{"iid":17,"state":"opened","assignees":[{"username":"old"},{"username":"concurrent"}]}`,
			`{"iid":17,"state":"opened","assignees":[{"username":"concurrent"},{"username":"new"}]}`, app.GitBoardIssues, app.GitBoardAssignees},
		{"GitLab merge", "gitlab.com", "projects/acme%2Frepo/merge_requests/17", "projects/acme%2Frepo/users", "mergeRequestSetReviewers",
			`{"iid":17,"state":"opened","reviewers":[{"username":"old"},{"username":"concurrent"}]}`,
			`{"iid":17,"state":"opened","reviewers":[{"username":"concurrent"},{"username":"new"}]}`, app.GitBoardPullRequests, app.GitBoardReviewers},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := false
			var methods []string
			cli := CLI{
				read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
					path, query, _ := strings.Cut(endpoint, "?")
					switch path {
					case tc.item:
						if writes {
							return tc.after, nil
						}
						return tc.before, nil
					case tc.catalog:
						params, _ := url.ParseQuery(query)
						if params.Get("page") != "1" {
							t.Fatalf("catalog page %s", endpoint)
						}
						return `[{"login":"new","username":"new","name":"New Person","id":89}]`, nil
					}
					return "", errors.New("unexpected read")
				},
				write: func(_ context.Context, _, _, _, endpoint string, raw []byte) (int, string, error) {
					if endpoint == "graphql" && strings.Contains(string(raw), "query BoardPermissions") {
						return 200, `{"data":{"project":{"viewerPermission":"WRITE","item":{"assignees":true,"userPermissions":{"assignees":true,"reviewers":true}}}}}`, nil
					}
					writes = true
					methods = append(methods, "GRAPHQL")
					if endpoint != "graphql" || !strings.Contains(string(raw), tc.update) || !strings.Contains(string(raw), "APPEND") || !strings.Contains(string(raw), "REMOVE") || strings.Contains(string(raw), "concurrent") {
						t.Fatalf("unexpected GraphQL change: %s %s", endpoint, raw)
					}
					return 200, `{"data":{}}`, nil
				},
				activityWrite: func(_ context.Context, _, _, _, method, endpoint string, raw []byte) (int, string, error) {
					writes = true
					methods = append(methods, method)
					var body map[string][]string
					key := "assignees"
					if tc.role == app.GitBoardReviewers {
						key = "reviewers"
					}
					want := "new"
					if method == "DELETE" {
						want = "old"
					}
					if err := json.Unmarshal(raw, &body); err != nil || endpoint != tc.update || len(body) != 1 || !slices.Equal(body[key], []string{want}) {
						t.Fatalf("unexpected REST change: %s %s %s", method, endpoint, raw)
					}
					return 200, `{}`, nil
				},
			}
			repo := app.HostedRepository{Host: tc.host, Repository: "acme/repo"}
			result, err := cli.ChangeGitBoardPeople(t.Context(), "/repo", repo, tc.kind, 17, tc.role,
				app.GitBoardSelectionChange{Add: []string{"new"}, Remove: []string{"old"}})
			selected := result.Item.Assignees
			if tc.role == app.GitBoardReviewers {
				selected = result.Item.Reviewers
			}
			wantMethods := []string{"DELETE", "POST"}
			if tc.host == "gitlab.com" {
				wantMethods = []string{"GRAPHQL"}
			}
			if err != nil || !slices.Equal(methods, wantMethods) || result.Warning != "" || !slices.Equal(selected, []string{"concurrent", "new"}) {
				t.Fatalf("result %+v, methods %v, error %v", result, methods, err)
			}
		})
	}
}

func TestGitBoardReviewersExcludeTheGitHubAuthorAndClosedPulls(t *testing.T) {
	for _, tc := range []struct {
		state, role, name string
		archived          bool
		want              error
	}{
		{"open", "WRITE", "AUTHOR", false, app.ErrInvalidGitBoard},
		{"closed", "WRITE", "new", false, app.ErrGitBoardChanged},
		{"open", "READ", "new", false, app.ErrGitBoardDenied},
		{"open", "WRITE", "new", true, app.ErrGitBoardDenied},
		{"open", "WRITE", "unrelated", false, app.ErrInvalidGitBoard},
	} {
		t.Run(tc.state+tc.role+tc.name, func(t *testing.T) {
			cli := CLI{
				read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
					if strings.Contains(endpoint, "/collaborators?") {
						return `[{"login":"author","id":12},{"login":"new","id":11}]`, nil
					}
					return `{"number":17,"state":"` + tc.state + `","user":{"login":"author"}}`, nil
				},
				write: func(_ context.Context, _, _, _, endpoint string, raw []byte) (int, string, error) {
					if endpoint != "graphql" || !strings.Contains(string(raw), "BoardPermissions") {
						t.Fatal("unexpected write")
					}
					result := map[string]any{"data": map[string]any{"project": map[string]any{
						"viewerPermission": tc.role, "isArchived": tc.archived, "item": map[string]any{},
					}}}
					body, _ := json.Marshal(result)
					return 200, string(body), nil
				},
				activityWrite: func(context.Context, string, string, string, string, string, []byte) (int, string, error) {
					t.Fatal("unexpected review request")
					return 0, "", nil
				},
			}
			repo := app.HostedRepository{Host: "github.com", Repository: "acme/repo"}
			_, err := cli.ChangeGitBoardPeople(t.Context(), "/repo", repo, app.GitBoardPullRequests, 17, app.GitBoardReviewers,
				app.GitBoardSelectionChange{Add: []string{tc.name}})
			if !errors.Is(err, tc.want) {
				t.Fatalf("error %v, want %v", err, tc.want)
			}
		})
	}
}

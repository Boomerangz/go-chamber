package githost

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestGitHubBoardSearchAcceptsQualifiersAndKeepsScope(t *testing.T) {
	repo := appgithost.HostedRepository{Host: "github.com", Repository: "acme/service", URL: "https://github.com/acme/service"}
	for _, test := range []struct {
		name, input, query, sort, order string
	}{
		{"explicit filters", "retry is:closed -label:\"build failure\" author:bob sort:created-asc",
			"repo:acme/service is:issue label:\"bug\" retry is:closed -label:\"build failure\" author:bob", "created", "asc"},
		{"quoted title", "\"log says is:closed\"", "repo:acme/service is:issue is:open in:title \"log says is:closed\" label:\"bug\" label:\"build failure\" assignee:@me", "updated", "desc"},
		{"deduplication", "labels:bug no:assignee created:>=2026-01-01",
			"repo:acme/service is:issue is:open label:\"build failure\" label:bug no:assignee created:>=2026-01-01", "updated", "desc"},
		{"allow repository already in scope", "repo:ACME/Service state:closed",
			"repo:acme/service is:issue label:\"bug\" label:\"build failure\" assignee:@me state:closed", "updated", "desc"},
		{"quoted URL", "in:body \"https://example.test/log\"",
			"repo:acme/service is:issue is:open label:\"bug\" label:\"build failure\" assignee:@me in:body \"https://example.test/log\"", "updated", "desc"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cli := CLI{read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
				_, raw, _ := strings.Cut(endpoint, "?")
				params, err := url.ParseQuery(raw)
				if err != nil || params.Get("q") != test.query || params.Get("sort") != test.sort || params.Get("order") != test.order {
					t.Fatalf("query=%q, sort=%q, order=%q, err=%v", params.Get("q"), params.Get("sort"), params.Get("order"), err)
				}
				return `{"items":[]}`, nil
			}}
			_, err := cli.ListGitBoardItems(t.Context(), "/repo", appgithost.GitBoardQuery{
				Repository: repo, Kind: appgithost.GitBoardIssues, State: "open", People: "assigned",
				Labels: []string{"bug", "build failure"}, Search: test.input, Page: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGitHubBoardSearchCannotLookUpOutsideTheSelectedRepositories(t *testing.T) {
	cli := CLI{read: func(_ context.Context, _, _, _, _ string, _ ...string) (string, error) {
		t.Fatal("requested an out-of-scope repository from GitHub")
		return "", nil
	}}
	_, err := cli.ListGitBoardItems(t.Context(), "/repo", appgithost.GitBoardQuery{
		Repository: appgithost.HostedRepository{Host: "github.com", Repository: "acme/service"},
		Kind:       appgithost.GitBoardIssues, State: "open", Search: "repo:foreign/service", Page: 1,
	})
	if !errors.Is(err, appgithost.ErrInvalidGitBoard) {
		t.Fatalf("got %v", err)
	}
}

func TestGitHubBoardSearchIsScopedAndSkipsForeignItems(t *testing.T) {
	repo := appgithost.HostedRepository{Host: "github.com", Repository: "acme/service", URL: "https://github.com/acme/service"}
	cli := CLI{read: func(_ context.Context, root, cli, host, endpoint string, _ ...string) (string, error) {
		path, rawQuery, _ := strings.Cut(endpoint, "?")
		params, err := url.ParseQuery(rawQuery)
		if root != "/repo" || cli != "gh" || host != "github.com" || path != "search/issues" || err != nil || params.Get("page") != "2" ||
			!strings.Contains(params.Get("q"), `repo:acme/service is:pr is:merged in:title "retry loop"`) {
			t.Fatalf("unexpected board request %s %s %s %s", root, cli, host, endpoint)
		}
		return `{"total_count":75,"items":[
			{"number":17,"title":"Fix retry loop","state":"closed","repository_url":"https://api.github.com/repos/acme/service","pull_request":{"merged_at":"2025-02-01T10:00:00Z"},"labels":[{"name":"bug"}]},
			{"number":18,"title":"Foreign item","state":"open","repository_url":"https://api.github.com/repos/acme/other","pull_request":{}}]}`, nil
	}}
	page, err := cli.ListGitBoardItems(context.Background(), "/repo", appgithost.GitBoardQuery{Repository: repo, Kind: appgithost.GitBoardPullRequests, State: "merged", Search: "retry loop", Page: 2})
	if err != nil || !page.More || len(page.Items) != 1 || page.Items[0].URL != repo.URL+"/pull/17" || page.Items[0].State != "merged" || len(page.Items[0].Labels) != 1 {
		t.Fatalf("page %+v, %v", page, err)
	}
}

func TestGitLabBoardUsesProjectMRQueryAndLocalIID(t *testing.T) {
	repo := appgithost.HostedRepository{Host: "gitlab.com", Repository: "team/nested/service", URL: "https://gitlab.com/team/nested/service"}
	cli := CLI{read: func(_ context.Context, _, cli, host, endpoint string, _ ...string) (string, error) {
		path, rawQuery, _ := strings.Cut(endpoint, "?")
		params, err := url.ParseQuery(rawQuery)
		if cli != "glab" || host != "gitlab.com" || path != "projects/team%2Fnested%2Fservice/merge_requests" || err != nil ||
			params.Get("state") != "opened" || params.Get("search") != "retry loop" || params.Get("in") != "title" {
			t.Fatalf("unexpected board request %s %s %s", cli, host, endpoint)
		}
		return `[{"id":123456,"iid":19,"title":"Retry loop","state":"opened","source_branch":"fix","target_branch":"main","labels":["bug"]}]`, nil
	}}
	page, err := cli.ListGitBoardItems(context.Background(), "/repo", appgithost.GitBoardQuery{Repository: repo, Kind: appgithost.GitBoardPullRequests, State: "open", Search: "retry loop", Page: 1})
	if err != nil || page.More || len(page.Items) != 1 || page.Items[0].URL != repo.URL+"/-/merge_requests/19" || page.Items[0].HeadBranch != "fix" {
		t.Fatalf("page %+v, %v", page, err)
	}
}

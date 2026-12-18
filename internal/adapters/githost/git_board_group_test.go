package githost

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"

	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestGitHubBoardGroupSearchKeepsRepositoryIdentityAndDropsUnreadableRepos(t *testing.T) {
	first := appgithost.HostedRepository{Host: "github.com", Repository: "acme/service", URL: "https://github.com/acme/service", Checkout: "service"}
	second := appgithost.HostedRepository{Host: "github.com", Repository: "acme/client", URL: "https://github.com/acme/client", Checkout: "projects/client"}
	private := appgithost.HostedRepository{Host: "github.com", Repository: "acme/private", URL: "https://github.com/acme/private", Checkout: "private"}
	cli := CLI{
		write: func(_ context.Context, cwd, executable, host, endpoint string, body []byte) (int, string, error) {
			if cwd != "/projects" || executable != "gh" || host != "github.com" || endpoint != "graphql" ||
				!strings.Contains(string(body), "query BoardGroup") || !strings.Contains(string(body), "nameWithOwner") {
				t.Fatalf("probe %s %s %s %s %s", cwd, executable, host, endpoint, body)
			}
			return 200, `{"data":{"r0":{"nameWithOwner":"Acme/Service"},"r1":{"nameWithOwner":"acme/client"},"r2":null},
				"errors":[{"type":"NOT_FOUND","path":["r2"],"message":"Could not resolve repository"}]}`, errors.New("exit status 1")
		},
		read: func(_ context.Context, cwd, executable, host, endpoint string, _ ...string) (string, error) {
			path, raw, _ := strings.Cut(endpoint, "?")
			params, _ := url.ParseQuery(raw)
			search := params.Get("q")
			if cwd != "/projects" || executable != "gh" || host != "github.com" || path != "search/issues" || params.Get("page") != "2" ||
				!strings.Contains(search, "repo:acme/service repo:acme/client is:issue is:open in:title") ||
				!strings.Contains(search, "author:@me") || strings.Contains(search, "acme/private") {
				t.Fatalf("search %s", endpoint)
			}
			return `{"total_count":72,"items":[
				{"number":12,"title":"Retry in client","state":"open","repository_url":"https://api.github.com/repos/acme/client"},
				{"number":12,"title":"Retry in service","state":"open","repository_url":"https://api.github.com/repos/Acme/Service"},
				{"number":12,"title":"Foreign item","state":"open","repository_url":"https://api.github.com/repos/acme/foreign"}]}`, nil
		},
	}
	page, err := cli.ListGitBoardGroup(t.Context(), "/projects", []appgithost.HostedRepository{first, second, private}, appgithost.GitBoardQuery{
		Kind: appgithost.GitBoardIssues, State: "open", People: "created", Search: "Retry", Page: 2,
	}, 0)
	if err != nil || !page.More || len(page.Items) != 2 || len(page.Excluded) != 1 || page.Excluded[0].Repository != private ||
		!reflect.DeepEqual(page.Items[0].Repository, &second) || !reflect.DeepEqual(page.Items[1].Repository, &first) {
		t.Fatalf("search page %+v, %v", page, err)
	}
}

func TestGitHubBoardGroupLooksUpTheSameNumberInEveryRepository(t *testing.T) {
	first := appgithost.HostedRepository{Host: "github.com", Repository: "acme/first", URL: "https://github.com/acme/first"}
	second := appgithost.HostedRepository{Host: "github.com", Repository: "acme/second", URL: "https://github.com/acme/second"}
	cli := CLI{write: func(_ context.Context, _, _, _, _ string, body []byte) (int, string, error) {
		if !strings.Contains(string(body), "item: pullRequest(number: $number)") {
			t.Fatalf("number lookup %s", body)
		}
		return 200, `{"data":{
			"r0":{"nameWithOwner":"acme/first","item":{"number":17,"title":"First","state":"OPEN","updatedAt":"2026-11-30T10:00:00Z"}},
			"r1":{"nameWithOwner":"acme/second","item":{"number":17,"title":"Second","state":"MERGED","updatedAt":"2026-12-02T10:00:00Z"}}
		}}`, nil
	}}
	page, err := cli.ListGitBoardGroup(t.Context(), "/projects", []appgithost.HostedRepository{first, second}, appgithost.GitBoardQuery{
		Kind: appgithost.GitBoardPullRequests, State: "open", Page: 1,
	}, 17)
	if err != nil || !page.Exact || len(page.Items) != 2 || page.Items[0].State != "merged" ||
		page.Items[0].URL != second.URL+"/pull/17" || page.Items[1].URL != first.URL+"/pull/17" {
		t.Fatalf("exact search %+v, %v", page, err)
	}
}

package githost

import (
	"context"
	"errors"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestGitHubIssueAndPullActivityReturnTypedCrossReferences(t *testing.T) {
	for _, kind := range []appgithost.GitBoardKind{appgithost.GitBoardIssues, appgithost.GitBoardPullRequests} {
		t.Run(string(kind), func(t *testing.T) {
			const timeline = `[
			  {"event":"commented","id":43,"user":{"id":7,"login":"owner"},"body":"Existing comment","created_at":"2025-03-03T11:00:00Z"},
			  {"event":"cross-referenced","actor":{"login":"contributor"},"created_at":"2025-03-03T12:00:00Z","source":{"type":"issue","issue":{"number":42,"title":"Related pull request","html_url":"https://github.com/Acme/Other/pull/42#discussion","pull_request":{}}}},
			  {"event":"cross-referenced","actor":{"login":"contributor"},"created_at":"2025-03-03T12:01:00Z","source":{"type":"issue","issue":{"number":43,"title":"Related issue","repository_url":"https://api.github.com/repos/acme/other"}}},
			  {"event":"cross-referenced","source":{"type":"issue","issue":{"number":44,"html_url":"https://github.com@example.com/acme/other/issues/44"}}}
			]`
			cli := CLI{read: func(_ context.Context, _, _, _, path string, _ ...string) (string, error) {
				switch path {
				case "user":
					return `{"id":7,"login":"owner"}`, nil
				case "repos/acme/service/issues/17":
					return `{"number":17}`, nil
				case "repos/acme/service/issues/17/timeline?per_page=30&page=1", "repos/acme/service/issues/17/timeline?page=1&per_page=30":
					return timeline, nil
				case "repos/acme/service/pulls/17/comments?per_page=30&page=1":
					return `[]`, nil
				default:
					return "", errors.New("unexpected read: " + path)
				}
			}}
			repo := appgithost.HostedRepository{Host: "github.com", Repository: "acme/service", URL: "https://github.com/acme/service"}
			result, err := cli.ReadGitBoardActivity(t.Context(), "/repo", repo, kind, 17, 1)
			if err != nil || len(result.Items) != 3 || result.Items[0].Version == "" {
				t.Fatalf("activity %+v, %v", result, err)
			}
			pull, issue := result.Items[1], result.Items[2]
			if pull.Reference == nil || pull.Reference.Kind != appgithost.GitBoardPullRequests || pull.Reference.URL != "https://github.com/acme/other/pull/42" ||
				pull.Reference.Title != "Related pull request" || pull.Author != "contributor" || pull.Date.Hour() != 12 || pull.ID == issue.ID {
				t.Fatalf("pull reference %+v / %+v", pull, pull.Reference)
			}
			if issue.Reference == nil || issue.Reference.URL != "https://github.com/acme/other/issues/43" || issue.Reference.Kind != appgithost.GitBoardIssues {
				t.Fatalf("issue reference %+v", issue.Reference)
			}
		})
	}
}

func TestGitLabOnlyInterpretsIssuableMentionsFromSystemNotes(t *testing.T) {
	ref := app.PullRequestRef{Host: "gitlab.com", Repository: "acme/group/service", URL: "https://gitlab.com/acme/group/service/-/issues/12", Number: 12}
	for _, tc := range []struct {
		body, url string
		system    bool
	}{
		{"mentioned in issue #42", "https://gitlab.com/acme/group/service/-/issues/42", true},
		{"mentioned in merge request sibling!42", "https://gitlab.com/acme/group/sibling/-/merge_requests/42", true},
		{"mentioned in issue other/deep/project#42", "https://gitlab.com/other/deep/project/-/issues/42", true},
		{"mentioned in !42", "https://gitlab.com/acme/group/service/-/merge_requests/42", true},
		{"mentioned in issue /other/deep/project#42", "https://gitlab.com/other/deep/project/-/issues/42", true},
		{"mentioned in issue #42", "", false},
		{"mentioned in commit acme/group/sibling@abcdef", "", true},
		{"mentioned in issue ../sibling#42", "", true},
		{"mentioned in merge request acme/group/sibling#42", "", true},
		{"mentioned in issue #42 see https://example.com", "", true},
	} {
		t.Run(tc.body+tc.url, func(t *testing.T) {
			note := hostedComment{ID: 1, System: tc.system, Body: tc.body, Author: activityActor{ID: 7, Username: "contributor"}}
			item := note.activity(ref, "note", 7)
			if tc.url == "" {
				if item.Reference != nil || item.Body != tc.body {
					t.Fatalf("unexpected reference %+v", item)
				}
			} else if item.Reference == nil || item.Reference.URL != tc.url || item.Author != "contributor" || item.Version != "" || item.CanReply {
				t.Fatalf("reference %+v / %+v", item, item.Reference)
			}
		})
	}
}

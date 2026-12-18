package githost

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestPublishGitHubReviewIncludesTheViewedCommit(t *testing.T) {
	ref, _ := app.ParsePullRequestURL("https://github.com/acme/service/pull/17")
	head := strings.Repeat("a", 40)
	subject := app.PullRequestSubject{PullRequestRef: ref, PullRequestMetadata: app.PullRequestMetadata{Head: head}}
	cli := CLI{write: func(_ context.Context, dir, bin, host, endpoint string, raw []byte) (int, string, error) {
		if dir != "/repo" || bin != "gh" || host != "github.com" || endpoint != "repos/acme/service/pulls/17/reviews" {
			t.Fatalf("wrong destination: %s %s %s %s", dir, bin, host, endpoint)
		}
		var body map[string]string
		if err := json.Unmarshal(raw, &body); err != nil || body["commit_id"] != head || body["body"] != "Needs a test" || body["event"] != "REQUEST_CHANGES" {
			t.Fatalf("wrong payload %s, %v", raw, err)
		}
		return 200, `{"id":21,"state":"CHANGES_REQUESTED","commit_id":"` + head + `"}`, nil
	}}
	if receipt := cli.PublishPullRequest(context.Background(), "/repo", subject, appgithost.PullRequestRequestChanges, "Needs a test"); receipt.Status != "published" || receipt.URL != ref.URL+"#pullrequestreview-21" {
		t.Fatalf("publication %+v", receipt)
	}
}

func TestGitLabVerdictAndCommentHaveSeparateOutcomes(t *testing.T) {
	ref, _ := app.ParsePullRequestURL("https://gitlab.com/acme/team/service/-/merge_requests/17")
	head := strings.Repeat("b", 40)
	subject := app.PullRequestSubject{PullRequestRef: ref, PullRequestMetadata: app.PullRequestMetadata{Head: head}}
	for _, action := range []appgithost.PullRequestPublicationAction{appgithost.PullRequestApprove, appgithost.PullRequestRequestChanges} {
		t.Run(string(action), func(t *testing.T) {
			calls := 0
			cli := CLI{write: func(_ context.Context, _, _, _, endpoint string, raw []byte) (int, string, error) {
				calls++
				switch calls {
				case 1:
					if action == appgithost.PullRequestApprove {
						if !strings.HasSuffix(endpoint, "/approve") || !strings.Contains(string(raw), head) {
							t.Fatalf("approval %s %s", endpoint, raw)
						}
						return 201, `{}`, nil
					}
					if endpoint != "graphql" || !strings.Contains(string(raw), "mergeRequestRequestChanges") || strings.Contains(string(raw), "Hello") {
						t.Fatalf("request changes %s %s", endpoint, raw)
					}
					return 200, `{"data":{"mergeRequestRequestChanges":{"mergeRequest":{"iid":"17"},"errors":[]}}}`, nil
				case 2:
					var body map[string]string
					if err := json.Unmarshal(raw, &body); err != nil || !strings.HasSuffix(endpoint, "/notes") || body["body"] != "Hello\n  \\/merge\nWorld" {
						t.Fatalf("note %s %s, %v", endpoint, raw, err)
					}
					return 403, `{}`, nil
				default:
					t.Fatal("extra write")
					return 0, "", nil
				}
			}}
			receipt := cli.PublishPullRequest(context.Background(), "/repo", subject, action, "Hello\n  /merge\nWorld")
			if receipt.Status != "partial" || !receipt.CanRetryComment || receipt.URL != ref.URL || calls != 2 {
				t.Fatalf("publication %+v; %d calls", receipt, calls)
			}
		})
	}
}

func TestGitLabGraphQLRejectionIsDefinitiveEvenWhenCLIExitsNonzero(t *testing.T) {
	ref, _ := app.ParsePullRequestURL("https://gitlab.com/acme/team/service/-/merge_requests/17")
	cli := CLI{write: func(_ context.Context, _, _, _, endpoint string, _ []byte) (int, string, error) {
		if endpoint != "graphql" {
			t.Fatalf("published a comment without a confirmed verdict: %s", endpoint)
		}
		return 200, `{"errors":[{"message":"not a reviewer"}],"data":{"mergeRequestRequestChanges":null}}`, errors.New("exit status 1")
	}}
	if receipt := cli.PublishPullRequest(context.Background(), "/repo", app.PullRequestSubject{PullRequestRef: ref},
		appgithost.PullRequestRequestChanges, "Needs a test"); receipt.Status != "rejected" {
		t.Fatalf("publication %+v", receipt)
	}
}

func TestParsePublicationResponseAllowsCLILineEndings(t *testing.T) {
	for _, tc := range []string{
		"HTTP/2.0 201 Created\nContent-Type: application/json\r\n\r\n{}",
		"HTTP/2.0 201 Created\n\r\n{}",
		"HTTP/2.0 201 Created\r\nContent-Type: application/json\r\n\r\n{}",
	} {
		if code, body, err := parsePublicationResponse(tc); err != nil || code != 201 || body != "{}" {
			t.Fatalf("response %q parsed as %d, %q, %v", tc, code, body, err)
		}
	}
}

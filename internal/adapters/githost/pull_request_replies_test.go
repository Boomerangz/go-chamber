package githost

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	appgithost "github.com/igorzygin/go-chamber/internal/app/githost"
)

func TestGitHubThreadReplyUsesVerifiedTopLevelComment(t *testing.T) {
	ref, _ := app.ParsePullRequestURL("https://github.com/acme/repo/pull/17")
	const prURL = "https://api.github.com/repos/acme/repo/pulls/17"
	for _, rootURL := range []string{prURL, "https://api.github.com/repos/acme/repo/pulls/18"} {
		writes := 0
		cli := CLI{
			read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
				switch endpoint {
				case "user":
					return `{"id":7,"login":"viewer"}`, nil
				case "repos/acme/repo/pulls/comments/12":
					return `{"id":12,"pull_request_url":"` + prURL + `","in_reply_to_id":11}`, nil
				case "repos/acme/repo/pulls/comments/11":
					return `{"id":11,"pull_request_url":"` + rootURL + `"}`, nil
				default:
					t.Errorf("unexpected read %s", endpoint)
					return "", errors.New("unexpected read")
				}
			},
			write: func(_ context.Context, _, _, _, endpoint string, raw []byte) (int, string, error) {
				writes++
				if endpoint != "repos/acme/repo/pulls/17/comments/11/replies" || string(raw) != `{"body":"A response"}` {
					t.Fatalf("write %s %s", endpoint, raw)
				}
				return 201, `{"id":19,"body":"A response","in_reply_to_id":11,"pull_request_url":"` + prURL + `","user":{"id":7,"login":"viewer"},"created_at":"2025-02-01T10:06:00Z"}`, nil
			},
		}
		got := cli.ReplyPullRequest(context.Background(), "/repo", ref, appgithost.PullRequestReplyInput{Comment: "inline-12", Body: "A response"})
		if rootURL != prURL {
			if got.Status != "rejected" || writes != 0 {
				t.Fatalf("foreign root: %+v, %d writes", got, writes)
			}
		} else if got.Status != "published" || got.Activity == nil || got.Activity.Parent != "inline-11" || got.Activity.Version == "" || writes != 1 {
			t.Fatalf("reply: %+v, %d writes", got, writes)
		}
	}
}

func TestGitLabThreadReplyRequiresMembershipAndEscapesQuickActions(t *testing.T) {
	ref, _ := app.ParsePullRequestURL("https://gitlab.com/acme/repo/-/merge_requests/17")
	const discussion = "0123456789abcdef0123456789abcdef01234567"
	const endpoint = "projects/acme%2Frepo/merge_requests/17/discussions/" + discussion
	for _, selector := range []string{"note-11", "note-99"} {
		writes := 0
		cli := CLI{
			read: func(_ context.Context, _, _, _, resource string, _ ...string) (string, error) {
				switch resource {
				case "user":
					return `{"id":7,"username":"viewer"}`, nil
				case endpoint:
					return `{"id":"` + discussion + `","notes":[{"id":10,"body":"root"},{"id":11,"body":"reply"}]}`, nil
				default:
					t.Errorf("unexpected read %s", resource)
					return "", errors.New("unexpected read")
				}
			},
			write: func(_ context.Context, _, _, _, resource string, raw []byte) (int, string, error) {
				writes++
				var payload map[string]string
				if err := json.Unmarshal(raw, &payload); err != nil || resource != endpoint+"/notes" || payload["body"] != "Example\n\\/merge" {
					t.Fatalf("write %s %s, %v", resource, raw, err)
				}
				return 201, `{"id":19,"body":"Example\n\\/merge","author":{"id":7,"username":"viewer"},"created_at":"2025-02-01T10:06:00Z"}`, nil
			},
		}
		got := cli.ReplyPullRequest(context.Background(), "/repo", ref, appgithost.PullRequestReplyInput{Comment: selector, Discussion: discussion, Body: "Example\n/merge"})
		if selector == "note-99" {
			if got.Status != "rejected" || writes != 0 {
				t.Fatalf("comment outside discussion: %+v, %d writes", got, writes)
			}
		} else if got.Status != "published" || got.Activity == nil || got.Activity.Parent != "note-10" || got.Activity.Discussion != discussion || got.Activity.Version == "" || writes != 1 {
			t.Fatalf("reply: %+v, %d writes", got, writes)
		}
	}
}

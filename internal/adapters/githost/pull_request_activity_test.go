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

func TestGitHubActivityUsesTimelineAndInlineComments(t *testing.T) {
	ref, _ := app.ParsePullRequestURL("https://github.com/acme/repo/pull/17")
	sha := strings.Repeat("a", 40)
	cli := CLI{read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
		switch endpoint {
		case "user":
			return `{"id":7}`, nil
		case "repos/acme/repo/issues/17/timeline?per_page=30&page=1":
			return `[{"event":"reviewed","id":9,"state":"approved","submitted_at":"2025-01-01T10:03:00Z","commit_id":"` + sha + `","user":{"id":8,"login":"reviewer"}},
				{"event":"committed","sha":"` + sha + `","message":"Fix parser","author":{"name":"A Developer","date":"2025-01-01T10:00:00Z"}},
				{"event":"commented","id":11,"body":"My note","created_at":"2025-01-01T10:02:00Z","updated_at":"2025-01-01T10:02:00Z","user":{"id":7,"login":"me"}}]`, nil
		case "repos/acme/repo/pulls/17/comments?per_page=30&page=1":
			return `[{"id":16,"body":"Inline reply","created_at":"2025-01-01T10:04:00Z","updated_at":"2025-01-01T10:04:00Z","user":{"id":8,"login":"reviewer"},"path":"src.go","line":5,"in_reply_to_id":15}]`, nil
		default:
			t.Errorf("unexpected read %q", endpoint)
			return "", errors.New("unexpected read")
		}
	}}
	page, err := cli.ReadPullRequestActivity(context.Background(), "/repo", ref, 1)
	if err != nil || len(page.Items) != 4 || page.More {
		t.Fatalf("activity %+v, %v", page, err)
	}
	if page.Items[0].Commit != sha || page.Items[1].Kind != "comment" || page.Items[1].Version == "" ||
		page.Items[2].Verdict != "approved" || page.Items[3].Path != "src.go" || page.Items[3].Version != "" || page.Items[3].Parent != "inline-15" {
		t.Fatalf("activity %+v", page.Items)
	}
}

func TestEditGitHubCommentRequiresOwnerItemAndVersion(t *testing.T) {
	ref, _ := app.ParsePullRequestURL("https://github.com/acme/repo/pull/17")
	const time = "2025-01-01T10:00:00Z"
	owner, number := "7", "17"
	currentBody := "original"
	writes := 0
	cli := CLI{
		read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
			if endpoint == "user" {
				return `{"id":7}`, nil
			}
			if endpoint != "repos/acme/repo/issues/comments/11" {
				t.Fatalf("unexpected read %q", endpoint)
			}
			return `{"id":11,"body":"` + currentBody + `","issue_url":"https://api.github.com/repos/acme/repo/issues/` + number + `","updated_at":"` + time + `","user":{"id":` + owner + `}}`, nil
		},
		activityWrite: func(_ context.Context, _, _, _, method, endpoint string, payload []byte) (int, string, error) {
			writes++
			var input map[string]string
			if err := json.Unmarshal(payload, &input); err != nil || input["body"] != "edited" || method != "PATCH" || endpoint != "repos/acme/repo/issues/comments/11" {
				t.Fatalf("unexpected write %s %s %s, %v", method, endpoint, payload, err)
			}
			return 200, `{"id":11,"body":"edited","updated_at":"` + time + `","user":{"id":7,"login":"me"}}`, nil
		},
	}
	text := "edited"
	change := appgithost.PullRequestCommentChange{ID: "comment-11", Version: commentVersion(time, "original"), Body: &text}
	for _, trial := range []struct {
		owner, number, body string
		want                error
	}{
		{"8", "17", "original", appgithost.ErrPullRequestCommentForbidden},
		{"7", "18", "original", appgithost.ErrPullRequestCommentForbidden},
		{"7", "17", "changed remotely", appgithost.ErrPullRequestCommentChanged},
		{"7", "17", "original", nil},
	} {
		owner, number, currentBody = trial.owner, trial.number, trial.body
		if _, err := cli.ChangePullRequestComment(context.Background(), "/repo", ref, change); !errors.Is(err, trial.want) {
			t.Fatalf("case %+v: %v", trial, err)
		}
	}
	if writes != 1 {
		t.Fatalf("%d writes, want 1", writes)
	}
}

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

func TestGitBoardPublishesScopedCommentsAndEscapesGitLabQuickActions(t *testing.T) {
	for _, tc := range []struct {
		host, item, endpoint, kind, body, saved string
		boardKind                               appgithost.GitBoardKind
	}{
		{"github.com", "repos/acme/repo/pulls/17", "repos/acme/repo/issues/17/comments", "comment-11", "hello\n/close",
			`{"id":11,"body":"hello\n/close","issue_url":"https://api.github.com/repos/acme/repo/issues/17","user":{"id":7}}`, appgithost.GitBoardPullRequests},
		{"gitlab.com", "projects/acme%2Frepo/issues/17", "projects/acme%2Frepo/issues/17/notes", "note-11", "hello\n\\/close",
			`{"id":11,"body":"hello\n\\/close","author":{"id":7}}`, appgithost.GitBoardIssues},
	} {
		t.Run(tc.host, func(t *testing.T) {
			cli := CLI{
				read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
					switch endpoint {
					case "user":
						return `{"id":7,"login":"viewer","username":"viewer"}`, nil
					case tc.item:
						return `{"number":17,"iid":17,"state":"open"}`, nil
					}
					return "", errors.New("unexpected read")
				},
				write: func(_ context.Context, _, _, _, endpoint string, body []byte) (int, string, error) {
					var payload map[string]string
					if err := json.Unmarshal(body, &payload); err != nil || endpoint != tc.endpoint || payload["body"] != tc.body {
						t.Fatalf("write %s %s", endpoint, body)
					}
					return 201, tc.saved, nil
				},
			}
			repo := appgithost.HostedRepository{Host: tc.host, Repository: "acme/repo", URL: "https://" + tc.host + "/acme/repo"}
			result, err := cli.PublishGitBoardDiscussion(t.Context(), "/repo", repo, tc.boardKind, 17,
				appgithost.GitBoardDiscussionInput{Action: appgithost.PullRequestComment, Body: "hello\n/close"})
			if err != nil || result.Status != "published" || result.Activity == nil || result.Activity.ID != tc.kind || result.Activity.Version == "" {
				t.Fatalf("receipt %+v, %v", result, err)
			}
		})
	}
}

func TestGitBoardRejectsCommentFromAnotherIssueAndVerdictForStaleHead(t *testing.T) {
	const other = `{"id":11,"body":"original","issue_url":"https://api.github.com/repos/acme/repo/issues/18","user":{"id":7},"updated_at":"then"}`
	const head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cli := CLI{
		read: func(_ context.Context, _, _, _, endpoint string, _ ...string) (string, error) {
			switch endpoint {
			case "user":
				return `{"id":7}`, nil
			case "repos/acme/repo/issues/comments/11":
				return other, nil
			case "repos/acme/repo/issues/17":
				return `{"number":17,"state":"open"}`, nil
			case "repos/acme/repo/pulls/17":
				return `{"number":17,"state":"open","head":{"sha":"` + head + `"}}`, nil
			}
			return "", errors.New("unexpected read")
		},
		write: func(context.Context, string, string, string, string, []byte) (int, string, error) {
			t.Fatal("unexpected publication")
			return 0, "", nil
		},
		activityWrite: func(context.Context, string, string, string, string, string, []byte) (int, string, error) {
			t.Fatal("unexpected change")
			return 0, "", nil
		},
	}
	repo := appgithost.HostedRepository{Host: "github.com", Repository: "acme/repo", URL: "https://github.com/acme/repo"}
	_, err := cli.ChangeGitBoardComment(t.Context(), "/repo", repo, appgithost.GitBoardIssues, 17,
		appgithost.PullRequestCommentChange{ID: "comment-11", Version: commentVersion("then", "original")})
	if !errors.Is(err, appgithost.ErrPullRequestCommentForbidden) {
		t.Fatalf("foreign comment error %v", err)
	}
	_, err = cli.PublishGitBoardDiscussion(t.Context(), "/repo", repo, appgithost.GitBoardPullRequests, 17,
		appgithost.GitBoardDiscussionInput{Action: appgithost.PullRequestApprove, Head: strings.Repeat("b", 40)})
	if !errors.Is(err, app.ErrPullRequestChanged) {
		t.Fatalf("stale verdict error %v", err)
	}
}

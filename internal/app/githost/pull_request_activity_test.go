package githost

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type activityHostStub struct {
	change func(context.Context, PullRequestCommentChange) (*PullRequestActivityItem, error)
}

func (activityHostStub) ReadPullRequestActivity(context.Context, string, app.PullRequestRef, int) (PullRequestActivityPage, error) {
	return PullRequestActivityPage{}, errors.New("unexpected activity read")
}

func (h activityHostStub) ChangePullRequestComment(ctx context.Context, _ string, _ app.PullRequestRef, input PullRequestCommentChange) (*PullRequestActivityItem, error) {
	return h.change(ctx, input)
}

func TestPullRequestActivitySerializesChangesToTheSameComment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	m, _, _, _ := newArchiveManager(t)
	session, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	pulls := NewPullRequests(m, &pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/service.git"}}, nil)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	activity := NewPullRequestActivity(pulls, activityHostStub{change: func(ctx context.Context, input PullRequestCommentChange) (*PullRequestActivityItem, error) {
		if *input.Body == "first" {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &PullRequestActivityItem{ID: input.ID}, nil
	}})
	first, second := "first", "second"
	const url = "https://github.com/acme/service/pull/17"
	change := PullRequestCommentChange{URL: url, ID: "comment-11", Version: strings.Repeat("a", 64), Body: &first}
	go func(input PullRequestCommentChange) {
		_, err := activity.Change(ctx, session.ID, input)
		done <- err
	}(change)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("first change did not start")
	}
	change.Body = &second
	if _, err := activity.Change(ctx, session.ID, change); !errors.Is(err, ErrPullRequestCommentBusy) {
		t.Errorf("overlapping change returned %v", err)
	}
	change.ID = "comment-12"
	if _, err := activity.Change(ctx, session.ID, change); err != nil {
		t.Errorf("unrelated comment was blocked: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

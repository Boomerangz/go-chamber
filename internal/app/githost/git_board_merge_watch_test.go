package githost

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
)

type gitBoardMergeWatchRepoStub struct {
	active map[string]GitBoardMergeWatch
}

func (s *gitBoardMergeWatchRepoStub) Save(_ context.Context, watch GitBoardMergeWatch) error {
	s.active[watch.Repository] = watch
	return nil
}

func (s *gitBoardMergeWatchRepoStub) List(context.Context) ([]GitBoardMergeWatch, error) {
	result := make([]GitBoardMergeWatch, 0, len(s.active))
	for _, watch := range s.active {
		result = append(result, watch)
	}
	return result, nil
}

func (s *gitBoardMergeWatchRepoStub) Stop(_ context.Context, repo string, _ int64) error {
	delete(s.active, repo)
	return nil
}

func (s *gitBoardMergeWatchRepoStub) Take(_ context.Context, watch GitBoardMergeWatch) (bool, error) {
	if s.active[watch.Repository].ID != watch.ID {
		return false, nil
	}
	delete(s.active, watch.Repository)
	return true, nil
}

type gitBoardMergeWatchReaderFunc func(context.Context, GitBoardMergeWatch) (GitBoardMergeWatchStatus, error)

func (f gitBoardMergeWatchReaderFunc) ReadGitBoardMergeWatch(ctx context.Context, watch GitBoardMergeWatch) (GitBoardMergeWatchStatus, error) {
	return f(ctx, watch)
}

type gitBoardMergeWatchPusherFunc func(context.Context, app.Notification) error

func (f gitBoardMergeWatchPusherFunc) Push(ctx context.Context, notification app.Notification) error {
	return f(ctx, notification)
}

func TestGitBoardMergeWatcherNotifiesOnlyConfirmedOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		states    []GitBoardMergeWatchStatus
		failIndex int
		want      string
	}{
		{
			name:      "auto-merge advances into the queue before merging",
			states:    []GitBoardMergeWatchStatus{{State: "open", Pending: true}, {State: "open"}, {State: "open", Pending: true}, {State: "merged"}},
			failIndex: -1, want: "GitHub PR #17 merged",
		},
		{
			name:      "PR closed",
			states:    []GitBoardMergeWatchStatus{{State: "open", Pending: true}, {State: "closed"}},
			failIndex: -1, want: "GitHub PR #17 closed",
		},
		{
			name:      "queue stopped following two confirmed observations",
			states:    []GitBoardMergeWatchStatus{{State: "open", Pending: true}, {State: "open"}, {State: "open"}, {State: "open"}, {State: "open"}},
			failIndex: 2, want: "GitHub PR #17 stopped waiting to merge",
		},
		{
			name:      "single missing entry and network error do not indicate failure",
			states:    []GitBoardMergeWatchStatus{{State: "open"}, {}, {State: "open", Pending: true}},
			failIndex: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &gitBoardMergeWatchRepoStub{active: map[string]GitBoardMergeWatch{
				"acme/service": {ID: "watch", Repository: "acme/service", Number: 17, Title: "Fix pagination"},
			}}
			var notifications []app.Notification
			calls := 0
			reader := gitBoardMergeWatchReaderFunc(func(_ context.Context, watch GitBoardMergeWatch) (GitBoardMergeWatchStatus, error) {
				if watch.Repository != "acme/service" || watch.Number != 17 {
					t.Fatalf("unexpected watch %+v", watch)
				}
				index := calls
				calls++
				if index == tc.failIndex {
					return GitBoardMergeWatchStatus{}, errors.New("host temporarily unavailable")
				}
				return tc.states[index], nil
			})
			watcher := NewGitBoardMergeWatcher(repo, reader, gitBoardMergeWatchPusherFunc(func(_ context.Context, note app.Notification) error {
				notifications = append(notifications, note)
				return nil
			}))
			for range tc.states {
				if err := watcher.poll(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if tc.want == "" {
				if len(notifications) != 0 || len(repo.active) != 1 {
					t.Fatalf("unconfirmed outcome: %+v, active %+v", notifications, repo.active)
				}
				return
			}
			if err := watcher.poll(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(notifications) != 1 || notifications[0].Title != tc.want || notifications[0].Body != "Fix pagination" ||
				notifications[0].URL != "https://github.com/acme/service/pull/17" || notifications[0].Tag == "" || len(repo.active) != 0 {
				t.Fatalf("notifications %+v, active %+v", notifications, repo.active)
			}
		})
	}
}

func TestGitBoardStartsWatchAndSilentlyStopsItOnExplicitCancellation(t *testing.T) {
	head := strings.Repeat("a", 40)
	repo := &gitBoardMergeWatchRepoStub{active: map[string]GitBoardMergeWatch{}}
	board := NewGitBoard(&pullRequestGitStub{remoteURLs: []string{"git@github.com:acme/service.git"}}, boardHostStub{
		update: func(_ string, _ HostedRepository, _ GitBoardKind, n int64, in GitBoardUpdate) (GitBoardItem, error) {
			item := GitBoardItem{Number: n, State: "open", Title: "Fix pagination"}
			if in.Action == "merge" && in.MergeMethod == "queue" {
				item.MergeState = &GitBoardMergeState{Queued: true, QueueEntry: "entry"}
			}
			return item, nil
		},
	}).WithMergeWatcher(NewGitBoardMergeWatcher(repo, nil, nil))
	target := HostedRepository{Host: "github.com", Repository: "acme/service"}
	if _, err := board.Update(t.Context(), "/repo", target, GitBoardPullRequests, 17,
		GitBoardUpdate{Action: "merge", MergeMethod: "queue", Head: head, BaseBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	watch := repo.active[target.Repository]
	if watch.ID == "" || watch.Number != 17 || watch.Title != "Fix pagination" {
		t.Fatalf("watch %+v", watch)
	}
	if _, err := board.Update(t.Context(), "/repo", target, GitBoardPullRequests, 17,
		GitBoardUpdate{Action: "dequeue", QueueEntry: "entry", Head: head, BaseBranch: "main"}); err != nil || len(repo.active) != 0 {
		t.Fatalf("cancel returned %v, active %+v", err, repo.active)
	}
}

func TestGitBoardMergeWatcherDiscardsAnObservationAfterTheWatchWasReplaced(t *testing.T) {
	first := GitBoardMergeWatch{ID: "old", Repository: "acme/service", Number: 17}
	repo := &gitBoardMergeWatchRepoStub{active: map[string]GitBoardMergeWatch{first.Repository: first}}
	reader := gitBoardMergeWatchReaderFunc(func(ctx context.Context, watch GitBoardMergeWatch) (GitBoardMergeWatchStatus, error) {
		if watch != first {
			t.Fatalf("unexpected observation %+v", watch)
		}
		replacement := watch
		replacement.ID = "new"
		_ = repo.Save(ctx, replacement)
		return GitBoardMergeWatchStatus{State: "closed"}, nil
	})
	watcher := NewGitBoardMergeWatcher(repo, reader, gitBoardMergeWatchPusherFunc(func(context.Context, app.Notification) error {
		t.Fatal("a stale observation must not notify")
		return nil
	}))
	if err := watcher.poll(t.Context()); err != nil || repo.active[first.Repository].ID != "new" {
		t.Fatalf("poll returned %v, active %+v", err, repo.active)
	}
}

package githost

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
)

type GitBoardMergeWatch struct {
	ID         string
	Repository string
	Number     int64
	Title      string
	Directory  string
}

type GitBoardMergeWatchStatus struct {
	State   string
	Pending bool
}

type GitBoardMergeWatchRepo interface {
	Save(context.Context, GitBoardMergeWatch) error
	List(context.Context) ([]GitBoardMergeWatch, error)
	Stop(context.Context, string, int64) error
	Take(context.Context, GitBoardMergeWatch) (bool, error)
}

type GitBoardMergeWatchReader interface {
	ReadGitBoardMergeWatch(context.Context, GitBoardMergeWatch) (GitBoardMergeWatchStatus, error)
}

type GitBoardMergeWatcher struct {
	repo   GitBoardMergeWatchRepo
	reader GitBoardMergeWatchReader
	push   app.Pusher

	// A poll may read GitHub while a board action is running. It cannot claim
	// a notification until the action has saved or canceled its watch.
	updateMu sync.Mutex
	inactive map[string]bool // only the polling loop reads and writes this map
}

func NewGitBoardMergeWatcher(repo GitBoardMergeWatchRepo, reader GitBoardMergeWatchReader, push app.Pusher) *GitBoardMergeWatcher {
	return &GitBoardMergeWatcher{repo: repo, reader: reader, push: push}
}

func (b *GitBoard) WithMergeWatcher(watcher *GitBoardMergeWatcher) *GitBoard {
	b.mergeWatcher = watcher
	return b
}

func (w *GitBoardMergeWatcher) Watch(ctx context.Context, interval time.Duration, logError func(error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := w.poll(ctx); err != nil && ctx.Err() == nil && logError != nil {
			logError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *GitBoardMergeWatcher) update(ctx context.Context, update func() (GitBoardItem, error), root string, target HostedRepository, number int64,
	start bool,
) (GitBoardItem, error) {
	w.updateMu.Lock()
	defer w.updateMu.Unlock()
	item, err := update()
	if err != nil {
		return item, err
	}
	// A disconnected browser must not lose a change already confirmed by GitHub.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	state := item.MergeState
	pending := state != nil && (state.Queued || state.AutoMergeAt != "")
	if start && item.State == "open" && pending {
		err = w.repo.Save(saveCtx, GitBoardMergeWatch{ID: rand.Text(), Repository: target.Repository, Number: number, Title: item.Title, Directory: root})
	} else if !start && item.State == "open" && !pending {
		err = w.repo.Stop(saveCtx, target.Repository, number)
	}
	if err != nil {
		return item, fmt.Errorf("%w: GitHub confirmed the change, but the notification state could not be saved", app.ErrPullRequestUnavailable)
	}
	return item, nil
}

func (w *GitBoardMergeWatcher) poll(ctx context.Context) error {
	watches, err := w.repo.List(ctx)
	if err != nil {
		return err
	}
	previous := w.inactive
	w.inactive = make(map[string]bool)
	var failures []error
	for _, watch := range watches {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		status, err := w.reader.ReadGitBoardMergeWatch(ctx, watch)
		if err != nil {
			continue // a failed observation says nothing about the PR
		}
		var outcome string
		switch status.State {
		case "merged", "closed":
			outcome = status.State
		case "open":
			if status.Pending {
				continue
			}
			w.inactive[watch.ID] = true
			if previous[watch.ID] {
				outcome = "stopped waiting to merge"
			}
		}
		if outcome == "" {
			continue
		}
		w.updateMu.Lock()
		taken, err := w.repo.Take(ctx, watch)
		w.updateMu.Unlock()
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !taken {
			continue
		}
		repo := HostedRepository{Host: "github.com", Repository: watch.Repository, URL: "https://github.com/" + watch.Repository}
		notice := app.Notification{
			Title: fmt.Sprintf("GitHub PR #%d %s", watch.Number, outcome),
			Body:  app.Clip(watch.Title),
			URL:   GitBoardItemURL(repo, GitBoardPullRequests, watch.Number),
			Tag:   "merge-" + watch.ID,
		}
		if err := w.push.Push(ctx, notice); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

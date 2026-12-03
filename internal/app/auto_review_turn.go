package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrAutoReviewOwnsSession = fmt.Errorf("%w: auto-review is using this session", domain.ErrSessionBusy)
	errAutoReviewTurnStopped = errors.New("the auto-review turn was stopped")
)

type autoReviewSender interface {
	SendAutoReview(context.Context, domain.TurnID, string, bool, chan<- domain.TurnResult) error
}

func (m *Manager) claimAutoReview(ctx context.Context, source, reviewer domain.SessionID) error {
	s, err := m.session(ctx, source)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrManagerClosed
	}
	if err := s.Workable(); err != nil {
		return err
	}
	if s.Status() == domain.StatusRunning || s.Snapshot().BackgroundTasks != 0 || m.reviewOwners[source] != "" {
		return fmt.Errorf("%w: wait for the implementation session and its background tasks to finish", domain.ErrSessionBusy)
	}
	m.reviewOwners[source], m.reviewOwners[reviewer] = reviewer, reviewer
	return nil
}

func (m *Manager) releaseAutoReview(source, reviewer domain.SessionID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.reviewOwners, source)
	delete(m.reviewOwners, reviewer)
}

func (m *Manager) autoReviewTurn(ctx context.Context, member, reviewer domain.SessionID, prompt string) (string, error) {
	s, err := m.session(ctx, member)
	if err != nil {
		return "", err
	}
	// Reviewers inspect the diff under the original read-only mode.
	m.mu.Lock()
	mode := s.PermissionMode()
	m.mu.Unlock()
	if member == reviewer && mode != "read-only" {
		return "", errors.New("the review session must stay in read-only mode")
	}
	if member != reviewer && mode == "read-only" {
		return "", errors.New("the implementation session is now read-only")
	}
	done := make(chan domain.TurnResult, 1)
	ctx = WithOrigin(ctx, domain.OriginAutoReview)
	if err := m.sendInput(ctx, member, prompt, nil, inputOptions{reviewResult: done, autoReview: reviewer}); err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		// Cancellation also stops the exact runtime turn. Give the manager
		// time to settle it and clear any outstanding requests before unlocking.
		m.awaitTurnEnd(context.WithoutCancel(ctx), s)
		return "", ctx.Err()
	case result := <-done:
		if !m.awaitTurnEnd(ctx, s) {
			return "", errors.New("the auto-review turn did not settle")
		}
		if result.Stopped {
			return "", errAutoReviewTurnStopped
		}
		if result.IsError {
			return "", errors.New(result.Error)
		}
		return result.Text, nil
	}
}

func (r *NativeRuntime) SendAutoReview(ctx context.Context, turn domain.TurnID, prompt string, readOnly bool, done chan<- domain.TurnResult) error {
	return r.send(ctx, turn, prompt, nil, nativeTurnOptions{reviewResult: done, autoReview: true, reviewReadOnly: readOnly})
}

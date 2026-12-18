package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrAutoReviewTurnStopped = errors.New("the auto-review turn was stopped")
	errAutoReviewTurnStopped = ErrAutoReviewTurnStopped
)

type autoReviewSender interface {
	SendAutoReview(context.Context, domain.TurnID, string, bool, chan<- domain.TurnResult) error
}

func (m *Manager) ClaimAutoReview(ctx context.Context, source, reviewer domain.SessionID) error {
	return m.claimAutoReview(ctx, source, reviewer)
}

func (m *Manager) ReleaseAutoReview(source, reviewer domain.SessionID) {
	m.releaseAutoReview(source, reviewer)
}

func (m *Manager) AutoReviewTurn(ctx context.Context, member, reviewer domain.SessionID, prompt string) (string, error) {
	return m.autoReviewTurn(ctx, member, reviewer, prompt)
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

type reviewHandoffSender interface {
	SendReviewHandoff(context.Context, domain.TurnID, string, chan<- domain.TurnResult) error
}

func (m *Manager) ReviewHandoff(ctx context.Context, id domain.SessionID, prompt string) (string, error) {
	return m.reviewHandoff(ctx, id, prompt)
}

func (m *Manager) reviewHandoff(ctx context.Context, id domain.SessionID, prompt string) (string, error) {
	done := make(chan domain.TurnResult, 1)
	if err := m.sendInput(ctx, id, prompt, nil, inputOptions{reviewResult: done}); err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case result := <-done:
		if result.Stopped {
			return "", errors.New("review handoff stopped")
		}
		if result.IsError {
			return "", fmt.Errorf("review handoff failed: %s", result.Error)
		}
		return result.Text, nil
	}
}

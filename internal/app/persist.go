package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// save persists the session's current state unless the session was deleted
// meanwhile: a late writer (a title generated after the fact, a turn that
// ended as the session went) must not bring a deleted record back.
func (m *Manager) save(ctx context.Context, s *domain.Session) (domain.SessionSnapshot, error) {
	m.mu.Lock()
	live := m.sessions[s.ID()] == s
	snap := s.Snapshot()
	m.mu.Unlock()
	if !live {
		return snap, fmt.Errorf("%w: %s", ErrSessionNotFound, s.ID())
	}
	return snap, m.cfg.Repo.Save(ctx, snap)
}

// settle saves and announces the session's state for a writer nobody waits
// on: a failed save still announces, a deleted session does neither.
func (m *Manager) settle(s *domain.Session) {
	snap, err := m.save(context.Background(), s)
	if errors.Is(err, ErrSessionNotFound) {
		return
	}
	m.cfg.Bus.Publish(domain.Event{SessionID: snap.ID, Type: domain.EventSessionState, Session: &snap})
}

// announce saves the session's current state and tells clients about it.
func (m *Manager) announce(ctx context.Context, s *domain.Session) (domain.SessionSnapshot, error) {
	snap, err := m.save(ctx, s)
	if err != nil {
		return snap, err
	}
	m.cfg.Bus.Publish(domain.Event{SessionID: snap.ID, Type: domain.EventSessionState, Session: &snap})
	return snap, nil
}

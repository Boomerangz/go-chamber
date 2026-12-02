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
//
// Saves write the whole row, so they are serialized and each snapshots the
// session only once it holds the turn: the last write is always the newest
// state, whichever use case finishes last.
func (m *Manager) save(ctx context.Context, s *domain.Session) (domain.SessionSnapshot, error) {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	return m.saveHeld(ctx, s)
}

// saveHeld is save for a caller holding saveMu.
func (m *Manager) saveHeld(ctx context.Context, s *domain.Session) (domain.SessionSnapshot, error) {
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
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	snap, err := m.saveHeld(context.Background(), s)
	if errors.Is(err, ErrSessionNotFound) {
		return
	}
	m.cfg.Bus.Publish(domain.Event{SessionID: snap.ID, Type: domain.EventSessionState, Session: &snap})
}

// announce saves the session's current state and tells clients about it;
// announcements go out in the order of the saves.
func (m *Manager) announce(ctx context.Context, s *domain.Session) (domain.SessionSnapshot, error) {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	snap, err := m.saveHeld(ctx, s)
	if err != nil {
		return snap, err
	}
	m.cfg.Bus.Publish(domain.Event{SessionID: snap.ID, Type: domain.EventSessionState, Session: &snap})
	return snap, nil
}

package app

import (
	"context"
	"errors"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// PermissionModeSetter is implemented by runtimes that can change the
// permission mode while running; ErrRestartRequired asks for a restart.
type PermissionModeSetter interface {
	SetPermissionMode(ctx context.Context, mode string) error
}

// SetPermissionMode chooses how the agent asks before acting. A runtime
// that can switch does so at once; otherwise the agent is restarted (resuming
// the conversation) now if idle, or before the next turn. A switch the agent
// refuses leaves the old mode in place.
func (m *Manager) SetPermissionMode(ctx context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error) {
	s, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if s.Agent() == domain.AgentAntigravity {
		unlock := m.lockAGY(id)
		defer unlock()
	}
	m.mu.Lock()
	old := s.PermissionMode()
	if s.Agent() == domain.AgentAntigravity && old == "full-access" && mode != old && domain.AcceptsPermissionMode(s.Agent(), mode) {
		if s.Status() == domain.StatusRunning || s.Snapshot().BackgroundTasks > 0 {
			m.mu.Unlock()
			return domain.SessionSnapshot{}, domain.ErrSessionBusy
		}
		err = s.SetPermissionMode(mode)
		stale := m.retire(s)
		m.mu.Unlock()
		m.publishStale(id, stale)
		return m.announce(ctx, s)
	}
	err = s.SetPermissionMode(mode)
	rt := m.runtimes[id]
	m.mu.Unlock()
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if rt != nil {
		err := ErrRestartRequired
		if setter, ok := rt.(PermissionModeSetter); ok {
			err = setter.SetPermissionMode(ctx, mode)
		}
		var stale []*domain.Request
		m.mu.Lock()
		switch {
		case errors.Is(err, ErrRestartRequired):
			if s.Status() == domain.StatusRunning || s.Snapshot().BackgroundTasks > 0 {
				m.restart[id] = true
			} else {
				stale = m.retire(s)
			}
		case err != nil:
			_ = s.SetPermissionMode(old)
			m.mu.Unlock()
			return domain.SessionSnapshot{}, err
		}
		m.mu.Unlock()
		m.publishStale(id, stale)
	}
	return m.announce(ctx, s)
}

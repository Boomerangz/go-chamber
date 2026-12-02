package app

import (
	"context"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// turnEndWait bounds how long a steer waits for the end of a turn the agent
// has already finished.
const turnEndWait = 5 * time.Second

// awaitTurnEnd reports whether the session's running turn ended within
// turnEndWait: the agent said it had no turn, and its end is on its way.
func (m *Manager) awaitTurnEnd(ctx context.Context, s *domain.Session) bool {
	deadline := time.NewTimer(turnEndWait)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		m.mu.Lock()
		running := s.Status() == domain.StatusRunning
		m.mu.Unlock()
		if !running {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-tick.C:
		}
	}
}

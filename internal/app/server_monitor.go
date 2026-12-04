package app

import (
	"context"
	"slices"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type ServerMonitor interface {
	Snapshot(context.Context) (domain.ServerMetrics, error)
}

// ProcessSessions links live runtime processes to their sessions. Shared CLI
// servers can own several sessions at once.
func (m *Manager) ProcessSessions() map[int32][]domain.SessionID {
	type processRuntime interface{ PID() int32 }
	m.mu.Lock()
	runtimes := make(map[domain.SessionID]processRuntime, len(m.runtimes))
	for id, rt := range m.runtimes {
		if process, ok := rt.(processRuntime); ok {
			runtimes[id] = process
		}
	}
	m.mu.Unlock()
	sessions := make(map[int32][]domain.SessionID)
	for id, rt := range runtimes {
		if pid := rt.PID(); pid > 0 {
			sessions[pid] = append(sessions[pid], id)
		}
	}
	for _, ids := range sessions {
		slices.Sort(ids)
	}
	return sessions
}

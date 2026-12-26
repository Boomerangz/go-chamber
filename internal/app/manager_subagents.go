package app

import (
	"context"

	"github.com/igorzygin/dsx/internal/domain"
)

// spawnSubagent creates and attaches a child session for an agent-spawned
// subagent thread.
func (m *Manager) spawnSubagent(parent *domain.Session, sp *domain.SubagentSpawn) {
	m.chatMu.Lock()
	defer m.chatMu.Unlock()
	m.mu.Lock()
	live := m.sessions[parent.ID()] == parent
	m.mu.Unlock()
	if !live || m.reattachSubagent(parent, sp.ThreadID) {
		return
	}
	ctx := context.Background()
	id, releaseID := m.reserveChildSessionID(ctx, sp.ThreadID)
	defer releaseID()
	child, err := domain.NewChildSession(id, parent.Agent(), parent.Cwd(), parent.ID())
	if err != nil {
		return
	}
	if parent.Agent() == domain.AgentNative {
		if err := child.SetPreset(parent.Preset()); err != nil {
			return
		}
	}
	if err := child.SetChatWorkspace(parent.ChatWorkspace()); err != nil {
		return
	}
	if sp.Title != "" {
		child.Rename(sp.Title)
	}
	if err := m.cfg.Repo.Save(ctx, child.Snapshot()); err != nil {
		return
	}
	if parent.Agent() == domain.AgentNative && m.cfg.CopyNativeOverrides != nil {
		_ = m.cfg.CopyNativeOverrides(ctx, parent.ID(), id)
	}
	m.mu.Lock()
	m.sessions[id] = child
	m.mu.Unlock()

	snap := child.Snapshot()
	m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventSessionState, Session: &snap})
	if _, err := m.ensureRuntimeFor(ctx, child, sp.ThreadID, true, false, nil); err != nil {
		return
	}
	m.settle(child)
}

// reattachSubagent resumes a known child thread a resumed parent reports
// again, rather than creating a duplicate child session.
func (m *Manager) reattachSubagent(parent *domain.Session, threadID string) bool {
	m.mu.Lock()
	var child *domain.Session
	for _, s := range m.sessions {
		if s.ParentID() == parent.ID() && s.NativeID() == threadID {
			child = s
			break
		}
	}
	m.mu.Unlock()
	if child == nil {
		return false
	}
	// The idle unload unsubscribed the thread; resume subscribes again.
	ctx := context.Background()
	if _, err := m.ensureRuntimeFor(ctx, child, threadID, false, false, nil); err != nil {
		return true
	}
	m.settle(child)
	return true
}

// loadedDescendants lists the root's subagent sessions with a runtime.
// The caller holds m.mu.
func (m *Manager) loadedDescendants(root *domain.Session) []*domain.Session {
	var out []*domain.Session
	for id, s := range m.sessions {
		if s != root && m.runtimes[id] != nil && m.rootOf(s) == root.ID() {
			out = append(out, s)
		}
	}
	return out
}

// codexFamilyBusy keeps parent and child subscriptions while their family works.
// The caller holds m.mu.
func (m *Manager) codexFamilyBusy(s *domain.Session) bool {
	family := m.rootOf(s)
	for id, candidate := range m.sessions {
		if candidate.Agent() != domain.AgentCodex || m.rootOf(candidate) != family {
			continue
		}
		if candidate.Status() == domain.StatusRunning || len(m.pending[id]) > 0 || candidate.Snapshot().BackgroundTasks > 0 {
			return true
		}
	}
	return false
}

// rootOf follows parents to the family's root. The caller holds m.mu.
func (m *Manager) rootOf(s *domain.Session) domain.SessionID {
	for s.ParentID() != "" {
		parent := m.sessions[s.ParentID()]
		if parent == nil {
			break
		}
		s = parent
	}
	return s.ID()
}

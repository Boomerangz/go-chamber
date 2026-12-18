package app

import (
	"context"
	"crypto/rand"
	"encoding/binary"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func randomIndex(n int) int {
	if n <= 1 {
		return 0
	}
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return int(binary.LittleEndian.Uint64(buf[:]) % uint64(n))
}

// NewSubagentName returns a random word-based subagent identifier (e.g.
// "amber-falcon") that is not reported as taken. If two-word candidates
// collide repeatedly, it widens to three-word names while remaining purely
// alphabetic words separated by hyphens.
func NewSubagentName(taken func(string) bool) string {
	adjs, nouns := domain.SubagentWordCounts()
	isTaken := func(candidate string) bool {
		return taken != nil && taken(candidate)
	}
	for range 32 {
		candidate := domain.SubagentNameAt(randomIndex(adjs), randomIndex(nouns))
		if !isTaken(candidate) {
			return candidate
		}
	}
	for range 32 {
		candidate := domain.SubagentTripleNameAt(randomIndex(adjs), randomIndex(adjs), randomIndex(nouns))
		if !isTaken(candidate) {
			return candidate
		}
	}
	return domain.SubagentTripleNameAt(randomIndex(adjs), randomIndex(adjs), randomIndex(nouns)) + "-" + domain.SubagentNameAt(randomIndex(adjs), randomIndex(nouns))
}

func (m *Manager) reserveChildSessionID(ctx context.Context, preferred string) (domain.SessionID, func()) {
	tryReserve := func(sid domain.SessionID) bool {
		m.mu.Lock()
		if m.reservedIDs == nil {
			m.reservedIDs = map[domain.SessionID]bool{}
		}
		if m.sessions[sid] != nil || m.reservedIDs[sid] {
			m.mu.Unlock()
			return false
		}
		m.reservedIDs[sid] = true
		m.mu.Unlock()
		if m.cfg.Repo != nil {
			if _, err := m.cfg.Repo.Get(ctx, sid); err == nil {
				m.mu.Lock()
				delete(m.reservedIDs, sid)
				m.mu.Unlock()
				return false
			}
		}
		return true
	}

	var chosen domain.SessionID
	if domain.IsWordSubagentName(preferred) && tryReserve(domain.SessionID(preferred)) {
		chosen = domain.SessionID(preferred)
	}
	if chosen == "" {
		taken := func(candidate string) bool {
			return !tryReserve(domain.SessionID(candidate))
		}
		chosen = domain.SessionID(NewSubagentName(taken))
		// Ensure reservation is held even on forced fallback.
		m.mu.Lock()
		if m.reservedIDs == nil {
			m.reservedIDs = map[domain.SessionID]bool{}
		}
		m.reservedIDs[chosen] = true
		m.mu.Unlock()
	}
	release := func() {
		m.mu.Lock()
		delete(m.reservedIDs, chosen)
		m.mu.Unlock()
	}
	return chosen, release
}

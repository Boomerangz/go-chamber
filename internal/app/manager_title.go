package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/dsx/internal/domain"
)

const titleTimeout = time.Minute

// ClipUTF8Bytes truncates text to at most limit UTF-8 bytes, adding an ellipsis when truncated.
func ClipUTF8Bytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + "…"
}

// ClipTitle normalizes whitespace and trims a session title to maxTitle runes.
func ClipTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if r := []rune(title); len(r) > maxTitle {
		title = string(r[:maxTitle])
	}
	return title
}

func clipTitle(title string) string { return ClipTitle(title) }

// nameFromTurn asks the agent's titler, once per session, for a name after
// its first successful turn; until then the first message names it.
func (m *Manager) nameFromTurn(s *domain.Session, rt AgentRuntime, res *domain.TurnResult) {
	if res == nil || res.IsError || res.Stopped || res.InterruptionReason != "" {
		return
	}
	m.mu.Lock()
	seed, ok := m.titleSeed[s.ID()]
	delete(m.titleSeed, s.ID())
	underGoal := s.Snapshot().Goal != nil
	closed := m.closed
	titler := m.sessionTitler(s.Agent(), rt)
	if !ok || closed || titler == nil || (s.Agent() == domain.AgentNative && underGoal) {
		m.mu.Unlock()
		return
	}
	reply := res.Text
	baseCtx := m.lifeCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	m.wg.Go(func() {
		ctx, cancel := context.WithTimeout(baseCtx, titleTimeout)
		defer cancel()
		title, err := titler.Title(ctx, seed, reply)
		if err != nil {
			if m.cfg.Logf != nil {
				m.cfg.Logf("session %s: no generated title: %v", s.ID(), err)
			}
			return
		}
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return
		}
		changed := s.Name(clipTitle(title), domain.TitleAgent)
		m.mu.Unlock()
		if changed {
			m.settle(s)
		}
	})
	m.mu.Unlock()
}

func (m *Manager) sessionTitler(agent domain.AgentKind, rt AgentRuntime) Titler {
	if configured := m.cfg.Titlers[agent]; configured != nil {
		return configured
	}
	titler, _ := rt.(Titler)
	return titler
}

// titleFromText names a session after its first message as it reads:
// markdown syntax dropped (the rule search snippets use), whitespace
// collapsed, and capped at the title length limit. A message of
// nothing but syntax keeps its words as typed.
func titleFromText(text string) string {
	title := domain.PlainText(text)
	if title == "" {
		title = strings.Join(strings.Fields(text), " ")
	}
	return clipTitle(title)
}

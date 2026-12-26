package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/igorzygin/dsx/internal/domain"
)

// takeStale removes and returns pending requests belonging to a session.
func (m *Manager) takeStale(id domain.SessionID) []*domain.Request {
	requests := m.pending[id]
	delete(m.pending, id)
	out := make([]*domain.Request, 0, len(requests))
	for _, req := range requests {
		out = append(out, req)
	}
	return out
}

// RespondRequest answers a pending blocking request.
func (m *Manager) RespondRequest(ctx context.Context, sessionID domain.SessionID, requestID domain.RequestID, answer RequestAnswer) error {
	if _, err := m.session(ctx, sessionID); err != nil {
		return err
	}
	m.mu.Lock()
	req := m.pending[sessionID][requestID]
	rt := m.runtimes[sessionID]
	if req != nil && rt != nil {
		// Claim it, so a second answer (double click, another tab) is refused.
		delete(m.pending[sessionID], requestID)
	}
	m.mu.Unlock()
	if req == nil || rt == nil {
		return fmt.Errorf("%w: %s", ErrRequestNotFound, requestID)
	}
	// The agent may reply the moment it hears the answer: its events wait
	// until the decision is in the transcript, so the reply comes after it,
	// as news to the owner who answered.
	hold := m.answerLock(sessionID)
	hold.Lock()
	defer hold.Unlock()
	if err := rt.Respond(ctx, requestID, answer); err != nil {
		m.mu.Lock()
		current := m.runtimes[sessionID] == rt
		if current {
			if m.pending[sessionID] == nil {
				m.pending[sessionID] = map[domain.RequestID]*domain.Request{}
			}
			m.pending[sessionID][requestID] = req
		} else {
			// The runtime died while we held the request, so detach never
			// saw it; nobody can answer it now.
			req.MarkStale()
		}
		m.mu.Unlock()
		if !current {
			m.cfg.Bus.Publish(domain.Event{SessionID: sessionID, Type: domain.EventRequestResolved, Request: req})
		}
		return err
	}
	data, _ := json.Marshal(answer)
	m.mu.Lock()
	_ = req.Resolve(data)
	m.mu.Unlock()
	// Answering is looking, from whichever device it came.
	decision := domain.ItemID(m.cfg.NewID())
	if OriginOf(ctx) == "" {
		_, _ = m.MarkSeen(ctx, sessionID, decision)
	}
	m.recordDecision(req, answer, decision, OriginOf(ctx))
	m.cfg.Bus.Publish(domain.Event{SessionID: sessionID, Type: domain.EventRequestResolved, Request: req})
	return nil
}

// recordDecision leaves the user's answer in the transcript as a one-line
// record, so it outlives the request card.
func (m *Manager) recordDecision(req *domain.Request, answer RequestAnswer, id domain.ItemID, origin domain.Origin) {
	item, err := domain.NewItem(id, req.SessionID, req.TurnID, "", domain.ItemDecision)
	if err != nil {
		return
	}
	item.Origin = origin
	item.Name = req.Title
	item.Decision = domain.DecisionFor(req.Kind, answer.Allow)
	item.Text = decisionText(answer)
	if item.Text == "" && req.Kind == domain.RequestQuestion && !answer.Allow {
		// A skipped question says what it asked.
		item.Text = firstQuestion(req.Payload)
	}
	_ = item.SetStatus(domain.ItemCompleted)
	m.cfg.Bus.Publish(domain.Event{SessionID: req.SessionID, Type: domain.EventItemUpdated, Item: item})
}

// firstQuestion reads the first question a question request asked.
func firstQuestion(payload json.RawMessage) string {
	var p struct {
		Input struct {
			Questions []struct {
				Question string `json:"question"`
			} `json:"questions"`
		} `json:"input"`
	}
	if json.Unmarshal(payload, &p) != nil || len(p.Input.Questions) == 0 {
		return ""
	}
	return p.Input.Questions[0].Question
}

// decisionText is the detail shown after a decision: the deny reason, the
// session-wide grant, or each question with its chosen answers.
func decisionText(a RequestAnswer) string {
	switch {
	case !a.Allow:
		return a.Message
	case len(a.Answers) > 0:
		questions := make([]string, 0, len(a.Answers))
		for q := range a.Answers {
			questions = append(questions, q)
		}
		sort.Strings(questions)
		lines := make([]string, len(questions))
		for i, q := range questions {
			lines[i] = q + " " + strings.Join(a.Answers[q], ", ")
		}
		return strings.Join(lines, "\n")
	case a.AllowForSession:
		return "for this session"
	}
	return ""
}

// PendingRequests returns every unanswered blocking request.
func (m *Manager) PendingRequests(context.Context) []domain.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Request
	for _, requests := range m.pending {
		for _, req := range requests {
			out = append(out, *req)
		}
	}
	return out
}

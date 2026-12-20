package tui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type questionSpec struct {
	Question    string `json:"question"`
	Header      string `json:"header"`
	MultiSelect bool   `json:"multiSelect"`
	Options     []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
}

// requestPanel drives keyboard interaction for the frontmost pending
// permission, question, or elicitation request.
type requestPanel struct {
	req         domain.Request
	active      bool
	showPayload bool

	// Permission deny-with-message mode
	enteringReason bool
	input          textinput.Model

	// Question mode
	questions []questionSpec
	qIdx      int
	optIdx    int
	selected  map[int]map[int]bool
	answers   map[string][]string
	otherMode bool
}

func newRequestPanel() requestPanel {
	ti := textinput.New()
	ti.CharLimit = 500
	ti.Width = 56
	return requestPanel{input: ti}
}

func (p *requestPanel) Sync(pending []domain.Request) {
	if len(pending) == 0 {
		p.active = false
		p.req = domain.Request{}
		return
	}
	next := pending[0]
	if p.active && p.req.ID == next.ID {
		return
	}
	p.req = next
	p.active = true
	p.showPayload = false
	p.enteringReason = false
	p.otherMode = false
	p.qIdx = 0
	p.optIdx = 0
	p.selected = make(map[int]map[int]bool)
	p.answers = make(map[string][]string)
	p.questions = parseQuestions(next)
	p.input.SetValue("")
	p.input.Blur()
	if next.Kind == domain.RequestElicitation || (next.Kind == domain.RequestQuestion && len(p.questions) == 0) {
		p.otherMode = true
		p.input.Placeholder = "Type your answer and press Enter (Esc to decline)..."
		p.input.Focus()
	}
}

func parseQuestions(req domain.Request) []questionSpec {
	var wrapper struct {
		Input struct {
			Questions []questionSpec `json:"questions"`
		} `json:"input"`
		Questions []questionSpec `json:"questions"`
	}
	if json.Unmarshal(req.Payload, &wrapper) != nil {
		return nil
	}
	if len(wrapper.Input.Questions) > 0 {
		return wrapper.Input.Questions
	}
	return wrapper.Questions
}

// Update processes a key press while a request is pending. When the user
// finishes answering, it returns (answer, true, nil).
func (p *requestPanel) Update(msg tea.KeyMsg) (app.RequestAnswer, bool, tea.Cmd) {
	if !p.active {
		return app.RequestAnswer{}, false, nil
	}
	switch p.req.Kind {
	case domain.RequestPermission:
		return p.updatePermission(msg)
	case domain.RequestQuestion:
		return p.updateQuestion(msg)
	default:
		return p.updateElicitation(msg)
	}
}

func (p *requestPanel) updatePermission(msg tea.KeyMsg) (app.RequestAnswer, bool, tea.Cmd) {
	if p.enteringReason {
		switch msg.String() {
		case "esc":
			p.enteringReason = false
			p.input.Blur()
			return app.RequestAnswer{}, false, nil
		case "enter":
			reason := strings.TrimSpace(p.input.Value())
			p.enteringReason = false
			p.input.Blur()
			return app.RequestAnswer{Allow: false, Message: reason}, true, nil
		}
		var cmd tea.Cmd
		p.input, cmd = p.input.Update(msg)
		return app.RequestAnswer{}, false, cmd
	}
	switch msg.String() {
	case "a", "y":
		return app.RequestAnswer{Allow: true}, true, nil
	case "s":
		return app.RequestAnswer{Allow: true, AllowForSession: true}, true, nil
	case "d", "n":
		return app.RequestAnswer{Allow: false}, true, nil
	case "r":
		p.enteringReason = true
		p.input.Placeholder = "Reason for denying..."
		p.input.SetValue("")
		p.input.Focus()
		return app.RequestAnswer{}, false, textinput.Blink
	case "v":
		p.showPayload = !p.showPayload
	}
	return app.RequestAnswer{}, false, nil
}

func (p *requestPanel) updateQuestion(msg tea.KeyMsg) (app.RequestAnswer, bool, tea.Cmd) {
	if p.otherMode || len(p.questions) == 0 {
		switch msg.String() {
		case "esc":
			if len(p.questions) > 0 {
				p.otherMode = false
				p.input.Blur()
				return app.RequestAnswer{}, false, nil
			}
			return app.RequestAnswer{Allow: false}, true, nil
		case "enter":
			val := strings.TrimSpace(p.input.Value())
			if val == "" {
				return app.RequestAnswer{}, false, nil
			}
			p.input.Blur()
			p.otherMode = false
			if len(p.questions) == 0 {
				key := p.req.Prompt
				if key == "" {
					key = p.req.Title
				}
				return app.RequestAnswer{Allow: true, Answers: map[string][]string{key: {val}}}, true, nil
			}
			q := p.questions[p.qIdx]
			p.answers[q.Question] = []string{val}
			return p.advanceQuestion()
		}
		var cmd tea.Cmd
		p.input, cmd = p.input.Update(msg)
		return app.RequestAnswer{}, false, cmd
	}

	q := p.questions[p.qIdx]
	total := len(q.Options) + 1 // +1 for "Other..."
	switch msg.String() {
	case "up", "k":
		if p.optIdx > 0 {
			p.optIdx--
		}
	case "down", "j":
		if p.optIdx < total-1 {
			p.optIdx++
		}
	case " ":
		if q.MultiSelect && p.optIdx < len(q.Options) {
			if p.selected[p.qIdx] == nil {
				p.selected[p.qIdx] = make(map[int]bool)
			}
			p.selected[p.qIdx][p.optIdx] = !p.selected[p.qIdx][p.optIdx]
		}
	case "enter":
		if p.optIdx == len(q.Options) {
			p.otherMode = true
			p.input.Placeholder = "Custom answer..."
			p.input.SetValue("")
			p.input.Focus()
			return app.RequestAnswer{}, false, textinput.Blink
		}
		if q.MultiSelect {
			var chosen []string
			for idx, opt := range q.Options {
				if p.selected[p.qIdx][idx] {
					chosen = append(chosen, opt.Label)
				}
			}
			if len(chosen) == 0 {
				chosen = []string{q.Options[p.optIdx].Label}
			}
			p.answers[q.Question] = chosen
		} else {
			p.answers[q.Question] = []string{q.Options[p.optIdx].Label}
		}
		return p.advanceQuestion()
	case "esc":
		return app.RequestAnswer{Allow: false}, true, nil
	}
	return app.RequestAnswer{}, false, nil
}

func (p *requestPanel) advanceQuestion() (app.RequestAnswer, bool, tea.Cmd) {
	if p.qIdx+1 < len(p.questions) {
		p.qIdx++
		p.optIdx = 0
		return app.RequestAnswer{}, false, nil
	}
	return app.RequestAnswer{Allow: true, Answers: p.answers}, true, nil
}

func (p *requestPanel) updateElicitation(msg tea.KeyMsg) (app.RequestAnswer, bool, tea.Cmd) {
	switch msg.String() {
	case "esc":
		return app.RequestAnswer{Allow: false}, true, nil
	case "enter":
		raw := strings.TrimSpace(p.input.Value())
		if raw == "" {
			return app.RequestAnswer{}, false, nil
		}
		var content json.RawMessage
		if json.Valid([]byte(raw)) {
			content = json.RawMessage(raw)
		} else {
			b, _ := json.Marshal(map[string]string{"response": raw})
			content = b
		}
		return app.RequestAnswer{Allow: true, Content: content}, true, nil
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return app.RequestAnswer{}, false, cmd
}

func (p *requestPanel) View(width int, st styles) string {
	if !p.active {
		return ""
	}
	var b strings.Builder
	switch p.req.Kind {
	case domain.RequestPermission:
		b.WriteString(st.badgeWarn.Render("PERMISSION REQUEST"))
		b.WriteString("  " + p.req.Gist() + "\n")
		if p.showPayload && len(p.req.Payload) > 0 {
			b.WriteString(st.muted.Render(compactJSON(p.req.Payload, 300)) + "\n")
		}
		if p.enteringReason {
			b.WriteString("Deny reason: " + p.input.View() + "\n")
			b.WriteString(st.muted.Render("Enter submit · Esc back"))
		} else {
			b.WriteString(st.accent.Render("[a] Allow  [s] Allow for session  [d] Deny  [r] Deny+msg  [v] Payload"))
		}
	case domain.RequestQuestion:
		b.WriteString(st.badgeWarn.Render(fmt.Sprintf("QUESTION (%d/%d)", p.qIdx+1, max(1, len(p.questions)))))
		if len(p.questions) == 0 {
			b.WriteString("  " + p.req.Gist() + "\n")
			b.WriteString(p.input.View() + "\n")
			b.WriteString(st.muted.Render("Enter submit · Esc skip"))
		} else {
			q := p.questions[p.qIdx]
			b.WriteString("  " + q.Question + "\n")
			if p.otherMode {
				b.WriteString("Other: " + p.input.View() + "\n")
				b.WriteString(st.muted.Render("Enter submit · Esc back"))
			} else {
				for i, opt := range q.Options {
					cursor := "  "
					if i == p.optIdx {
						cursor = "▸ "
					}
					box := ""
					if q.MultiSelect {
						if p.selected[p.qIdx][i] {
							box = "[x] "
						} else {
							box = "[ ] "
						}
					}
					line := cursor + box + opt.Label
					if opt.Description != "" {
						line += " — " + opt.Description
					}
					if i == p.optIdx {
						b.WriteString(st.selected.Render(line) + "\n")
					} else {
						b.WriteString(line + "\n")
					}
				}
				otherCursor := "  "
				if p.optIdx == len(q.Options) {
					otherCursor = "▸ "
				}
				b.WriteString(otherCursor + "Other (custom answer)…\n")
				if q.MultiSelect {
					b.WriteString(st.muted.Render("↑/↓ move · Space toggle · Enter confirm · Esc skip"))
				} else {
					b.WriteString(st.muted.Render("↑/↓ move · Enter select · Esc skip"))
				}
			}
		}
	default:
		b.WriteString(st.badgeWarn.Render("ELICITATION") + "  " + p.req.Gist() + "\n")
		b.WriteString(p.input.View() + "\n")
		b.WriteString(st.muted.Render("Enter submit (text or JSON) · Esc decline"))
	}
	return st.reqBox.Width(max(30, width-2)).Render(b.String())
}

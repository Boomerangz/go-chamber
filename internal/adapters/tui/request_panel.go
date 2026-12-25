package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/domain"
)

type requestResultMsg struct {
	key chatKey
	id  domain.RequestID
	err error
}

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
	req           domain.Request
	active        bool
	showPayload   bool
	payloadOffset int
	responding    bool
	permissionIdx int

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
	p.payloadOffset = 0
	p.responding = false
	p.permissionIdx = 2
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
	if !p.active || p.responding {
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
	if p.showPayload {
		switch msg.String() {
		case "esc", "v":
			p.showPayload = false
		case "up", "pgup":
			p.payloadOffset = max(0, p.payloadOffset-3)
		case "down", "pgdown":
			p.payloadOffset += 3
		}
		return app.RequestAnswer{}, false, nil
	}
	switch msg.String() {
	case "left", "up", "shift+tab":
		p.permissionIdx = (p.permissionIdx + 2) % 3
	case "right", "down", "tab":
		p.permissionIdx = (p.permissionIdx + 1) % 3
	case "enter":
		return app.RequestAnswer{Allow: p.permissionIdx != 2, AllowForSession: p.permissionIdx == 1}, true, nil
	case "a", "y":
		return app.RequestAnswer{Allow: true}, true, nil
	case "s":
		return app.RequestAnswer{Allow: true, AllowForSession: true}, true, nil
	case "d", "n", "esc":
		return app.RequestAnswer{Allow: false}, true, nil
	case "r":
		p.enteringReason = true
		p.input.Placeholder = "Why should the agent skip this?"
		p.input.SetValue("")
		p.input.Focus()
		return app.RequestAnswer{}, false, textinput.Blink
	case "v":
		p.showPayload = true
		p.payloadOffset = 0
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

func (p *requestPanel) View(width, height int, st styles) string {
	if !p.active {
		return ""
	}
	inner := max(8, width-4)
	box := st.reqBox.Width(max(10, width-2)).MaxWidth(width).MaxHeight(height)
	if p.responding {
		return box.Render(st.badgeWarn.Render("Submitting decision…"))
	}
	var b strings.Builder
	switch p.req.Kind {
	case domain.RequestPermission:
		b.WriteString(st.badgeWarn.Render("PERMISSION REQUEST") + "\n")
		if p.showPayload {
			var pretty bytes.Buffer
			payload := string(p.req.Payload)
			if json.Indent(&pretty, p.req.Payload, "", "  ") == nil {
				payload = pretty.String()
			}
			lines := strings.Split(ansi.Hardwrap(payload, inner, true), "\n")
			rows := max(1, height-4)
			p.payloadOffset = min(p.payloadOffset, max(0, len(lines)-rows))
			end := min(len(lines), p.payloadOffset+rows)
			b.WriteString(strings.Join(lines[p.payloadOffset:end], "\n") + "\n")
			b.WriteString(st.muted.Render(fmt.Sprintf("%d–%d / %d · ↑/↓ scroll · Esc back", p.payloadOffset+1, end, len(lines))))
			return box.Render(b.String())
		}
		gist := strings.Split(ansi.Wrap(p.req.Gist(), inner, ""), "\n")
		rows := max(1, height-7)
		if len(gist) > rows {
			gist = append(gist[:rows-1], truncateVisual(gist[rows-1]+" …", inner))
		}
		b.WriteString(strings.Join(gist, "\n") + "\n")
		if p.enteringReason {
			p.input.Width = max(8, inner-2)
			b.WriteString(p.input.View() + "\n")
			b.WriteString(st.muted.Render("Enter deny with reason · Esc back"))
		} else {
			choices := []string{"Allow once", "Allow for session", "Deny"}
			for i, choice := range choices {
				if i > 0 {
					b.WriteString("  ")
				}
				if i == p.permissionIdx {
					b.WriteString(st.selectedRow.Render("▸ " + choice))
				} else {
					b.WriteString("  " + choice)
				}
			}
			b.WriteString("\n" + st.muted.Render("←/→ choose · Enter confirm · Esc deny") + "\n")
			b.WriteString(st.muted.Render("r reason · v details"))
		}
	case domain.RequestQuestion:
		b.WriteString(st.badgeWarn.Render(fmt.Sprintf("QUESTION (%d/%d)", p.qIdx+1, max(1, len(p.questions)))))
		if len(p.questions) == 0 {
			b.WriteString("  " + p.req.Gist() + "\n")
			b.WriteString(p.input.View() + "\n")
			b.WriteString(st.muted.Render("Enter submit · Esc skip"))
		} else {
			q := p.questions[p.qIdx]
			b.WriteString("  " + truncateVisual(q.Question, max(8, inner-15)) + "\n")
			if p.otherMode {
				b.WriteString("Other: " + p.input.View() + "\n")
				b.WriteString(st.muted.Render("Enter submit · Esc back"))
			} else {
				rows := max(1, height-4)
				total := len(q.Options) + 1
				start := adjustScroll(0, p.optIdx, rows, total)
				end := min(total, start+rows)
				for i := start; i < min(end, len(q.Options)); i++ {
					opt := q.Options[i]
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
					line = ansi.Truncate(line, inner, "…")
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
				if end == total {
					b.WriteString(otherCursor + "Other (custom answer)…\n")
				}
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
	return box.Render(b.String())
}

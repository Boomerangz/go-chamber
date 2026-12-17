package domain

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Transcript is a session's events folded into their items, the way clients
// fold them.
type Transcript struct {
	order  []ItemID
	items  map[ItemID]Item
	Result *TurnResult
}

func Fold(events []Event) *Transcript {
	t := &Transcript{items: map[ItemID]Item{}}
	for _, ev := range events {
		switch {
		case ev.Type == EventItemUpdated && ev.Item != nil:
			t.put(*ev.Item)
		case ev.Type == EventTextDelta && ev.Delta != nil:
			if it, ok := t.items[ev.Delta.ItemID]; ok {
				it.Text += ev.Delta.Text
				t.put(it)
			}
		case ev.Type == EventTurnEnded:
			t.Result = ev.Result
		}
	}
	return t
}

func (t *Transcript) put(it Item) {
	if _, ok := t.items[it.ID]; !ok {
		t.order = append(t.order, it.ID)
	}
	t.items[it.ID] = it
}

// Items returns the folded items in order of first appearance.
func (t *Transcript) Items() []Item {
	out := make([]Item, 0, len(t.order))
	for _, id := range t.order {
		out = append(out, t.items[id])
	}
	return out
}

// Final is the agent's last message.
func (t *Transcript) Final() string {
	for i := len(t.order) - 1; i >= 0; i-- {
		if it := t.items[t.order[i]]; it.Kind == ItemAssistantMessage && it.Text != "" {
			return it.Text
		}
	}
	if t.Result != nil {
		return t.Result.Text
	}
	return ""
}

// Activity is the last n lines of work: everything but the conversation.
func (t *Transcript) Activity(n int) []string {
	var out []string
	for _, id := range t.order {
		it := t.items[id]
		if it.Kind == ItemUserMessage || it.Kind == ItemAssistantMessage {
			continue
		}
		if l := TranscriptLine(it, 160); l != "" {
			out = append(out, l)
		}
	}
	return out[max(0, len(out)-n):]
}

// Render formats the transcript as text, cut from the front to at most maxBytes.
func (t *Transcript) Render(maxBytes int) string {
	var lines []string
	for _, id := range t.order {
		limit := 300
		if k := t.items[id].Kind; k == ItemUserMessage || k == ItemAssistantMessage {
			limit = 0
		}
		if l := TranscriptLine(t.items[id], limit); l != "" {
			lines = append(lines, l)
		}
	}
	text := strings.Join(lines, "\n")
	if maxBytes <= 0 || len(text) <= maxBytes {
		return text
	}
	cut := len(text) - maxBytes
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	return "[earlier transcript cut: raise max_chars or pass a later since_seq]\n" + text[cut:]
}

// TranscriptLine formats one item as a single line of text.
func TranscriptLine(it Item, limit int) string {
	switch it.Kind {
	case ItemUserMessage:
		who := "user"
		if it.Origin != "" {
			who += " (" + string(it.Origin) + ")"
		}
		return who + ": " + shortText(it.Text, limit)
	case ItemAssistantMessage:
		return "assistant: " + shortText(it.Text, limit)
	case ItemToolCall, ItemCommand:
		return "tool " + toolTranscriptLine(it, limit)
	case ItemFileChange:
		return "edit " + it.Path
	case ItemSubagent:
		return "subagent: " + shortText(cmp.Or(it.Text, it.Name), limit)
	case ItemPlan:
		return "plan: " + shortText(it.Text, limit)
	case ItemError:
		return "error: " + shortText(it.Text, limit)
	case ItemDecision:
		l := string(it.Decision) + " " + cmp.Or(it.Name, "request")
		if it.Text != "" {
			l += ": " + shortText(it.Text, limit)
		}
		return l
	case ItemHook:
		if it.Outcome == HookBlocked || it.Outcome == HookError {
			return "hook " + it.Name + " " + string(it.Outcome) + ": " + shortText(it.Text, limit)
		}
	}
	return ""
}

func toolTranscriptLine(it Item, limit int) string {
	l := strings.TrimSpace(cmp.Or(it.Name, "command") + " " + shortText(inputGist(it.Input), limit))
	switch {
	case it.ExitCode != nil:
		l += fmt.Sprintf(" (exit %d)", *it.ExitCode)
	case it.Status == ItemFailed:
		l += " (failed)"
	case !it.Status.Terminal():
		l += " (running)"
	}
	return l
}

func inputGist(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return string(raw)
	}
	for _, k := range []string{"command", "cmd", "file_path", "path", "pattern", "url", "query", "description", "prompt"} {
		switch v := args[k].(type) {
		case string:
			return v
		case []any:
			parts := make([]string, 0, len(v))
			for _, p := range v {
				parts = append(parts, fmt.Sprint(p))
			}
			return strings.Join(parts, " ")
		}
	}
	return string(raw)
}

func shortText(s string, limit int) string {
	s = strings.TrimSpace(s)
	if limit == 0 || utf8.RuneCountInString(s) <= limit {
		return s
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return s
}

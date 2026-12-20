package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const toolGroupMin = 3

var (
	editTools = map[string]bool{
		"Edit": true, "MultiEdit": true, "Write": true, "NotebookEdit": true,
		"edit": true, "write": true, "apply_patch": true,
	}
	readTools = map[string]bool{
		"Read": true, "NotebookRead": true, "read_file": true, "read": true,
	}
	searchTools = map[string]bool{
		"Grep": true, "Glob": true, "LS": true, "grep": true, "glob": true, "search": true,
	}
)

type renderEntry struct {
	item  domain.Item
	group []domain.Item
}

// isBlankItem hides empty assistant/reasoning shells (emitted between tool
// steps by Native/Codex) and silent hooks, matching web/src/lib/tree.ts.
func isBlankItem(item domain.Item) bool {
	switch item.Kind {
	case domain.ItemAssistantMessage, domain.ItemReasoning:
		return strings.TrimSpace(item.Text) == ""
	case domain.ItemHook:
		return strings.TrimSpace(item.Text) == "" &&
			item.Outcome != domain.HookBlocked &&
			item.Outcome != domain.HookError &&
			item.Status != domain.ItemFailed
	default:
		return false
	}
}

func isGroupableTool(item domain.Item) bool {
	if item.Kind != domain.ItemToolCall && item.Kind != domain.ItemCommand {
		return false
	}
	if editTools[item.Name] {
		return false
	}
	return item.Status == domain.ItemCompleted || item.Status == domain.ItemFailed
}

func isCompletedReasoning(item domain.Item) bool {
	return item.Kind == domain.ItemReasoning && item.Status == domain.ItemCompleted
}

func isLookTool(item domain.Item) bool {
	return item.Kind == domain.ItemToolCall && (readTools[item.Name] || searchTools[item.Name])
}

func groupTranscriptItems(items []domain.Item) []renderEntry {
	var out []renderEntry
	var run []domain.Item
	flush := func() {
		if len(run) == 0 {
			return
		}
		toolCount := 0
		allLook := true
		for _, it := range run {
			if !isCompletedReasoning(it) {
				toolCount++
				if !isLookTool(it) {
					allLook = false
				}
			}
		}
		if toolCount >= toolGroupMin || (toolCount >= 2 && allLook) {
			out = append(out, renderEntry{item: run[0], group: append([]domain.Item(nil), run...)})
		} else {
			for _, it := range run {
				out = append(out, renderEntry{item: it})
			}
		}
		run = run[:0]
	}

	for _, it := range items {
		if isBlankItem(it) {
			continue
		}
		if !isGroupableTool(it) && !isCompletedReasoning(it) {
			flush()
			out = append(out, renderEntry{item: it})
			continue
		}
		if len(run) > 0 && it.TurnID != "" && run[0].TurnID != "" && it.TurnID != run[0].TurnID {
			flush()
		}
		run = append(run, it)
	}
	flush()
	return out
}

type groupTally struct {
	key      string
	verb     string
	one      string
	many     string
	count    int
	distinct bool
	seen     map[string]bool
}

func summarizeToolGroup(items []domain.Item) string {
	var order []string
	tallies := map[string]*groupTally{}
	failures := 0

	for _, it := range items {
		if it.Kind == domain.ItemReasoning {
			continue
		}
		if it.Status == domain.ItemFailed || (it.Kind == domain.ItemCommand && it.ExitCode != nil && *it.ExitCode != 0) {
			failures++
		}
		key, verb, one, many, distinct := toolCategory(it)
		t, ok := tallies[key]
		if !ok {
			t = &groupTally{key: key, verb: verb, one: one, many: many, distinct: distinct, seen: map[string]bool{}}
			tallies[key] = t
			order = append(order, key)
		}
		t.count++
		if distinct {
			t.seen[toolTargetKey(it)] = true
		}
	}

	parts := make([]string, 0, len(order))
	for _, key := range order {
		t := tallies[key]
		if t.one == "" {
			if t.count > 1 {
				parts = append(parts, fmt.Sprintf("%s ×%d", t.verb, t.count))
			} else {
				parts = append(parts, t.verb)
			}
			continue
		}
		n := t.count
		if t.distinct {
			n = len(t.seen)
		}
		unit := t.many
		if n == 1 {
			unit = t.one
		}
		parts = append(parts, fmt.Sprintf("%s %d %s", t.verb, n, unit))
	}
	summary := strings.Join(parts, " · ")
	if len(summary) > 0 {
		summary = strings.ToUpper(summary[:1]) + summary[1:]
	}
	if failures > 0 {
		summary += fmt.Sprintf(" (%d failed)", failures)
	}
	return summary
}

func toolCategory(it domain.Item) (key, verb, one, many string, distinct bool) {
	if it.Kind == domain.ItemCommand {
		return "ran", "ran", "command", "commands", false
	}
	switch {
	case readTools[it.Name]:
		return "read", "read", "file", "files", true
	case searchTools[it.Name]:
		return "searched", "searched", "pattern", "patterns", false
	case it.Name == "WebFetch":
		return "fetched", "fetched", "page", "pages", false
	case it.Name == "WebSearch" || it.Name == "webSearch":
		return "web", "ran", "web search", "web searches", false
	default:
		name := it.Name
		if name == "" {
			name = "tool"
		}
		return "tool:" + name, name, "", "", false
	}
}

func toolTargetKey(it domain.Item) string {
	if len(it.Input) > 0 {
		var m map[string]any
		if json.Unmarshal(it.Input, &m) == nil {
			for _, k := range []string{"file_path", "path", "notebook_path"} {
				if v, ok := m[k].(string); ok && v != "" {
					return v
				}
			}
		}
	}
	return string(it.ID)
}

// RenderTranscript renders the full scrollable conversation transcript for the
// active session, hiding blank shells and collapsing consecutive tool runs
// unless expanded via Ctrl+O / /expand.
func RenderTranscript(tr *remoteclient.Transcript, width int, st styles) string {
	if tr == nil {
		return ""
	}
	if width < 20 {
		width = 80
	}
	var b strings.Builder
	if tr.HasMoreHistory {
		b.WriteString(st.muted.Render(fmt.Sprintf("▲ Scroll to top to load earlier history (oldest seq %d)", tr.OldestSeq)))
		b.WriteString("\n\n")
	}

	entries := groupTranscriptItems(tr.Items)
	if len(entries) == 0 {
		if tr.Session.Status == domain.StatusRunning {
			b.WriteString(st.muted.Render("⋯ Agent is working…"))
		} else {
			b.WriteString(st.muted.Render("No messages yet. Type a prompt below and press Enter."))
		}
		return b.String()
	}

	for i, entry := range entries {
		if i > 0 {
			b.WriteString("\n")
		}
		if len(entry.group) > 0 {
			if !tr.ExpandAll {
				summary := summarizeToolGroup(entry.group)
				b.WriteString(st.toolHeader.Render("▸ "+summary) + "  " + st.muted.Render("[Ctrl+O]"))
				b.WriteString("\n")
				continue
			}
			b.WriteString(st.toolHeader.Render("▾ "+summarizeToolGroup(entry.group)) + "\n")
			for _, member := range entry.group {
				b.WriteString(renderItem(member, true, width, st))
				b.WriteString("\n")
			}
			continue
		}
		b.WriteString(renderItem(entry.item, tr.IsExpanded(entry.item.ID), width, st))
		b.WriteString("\n")
	}
	if tr.Session.Status == domain.StatusRunning {
		last := entries[len(entries)-1]
		if len(last.group) > 0 || last.item.Status.Terminal() {
			b.WriteString("\n" + st.muted.Render("⋯ Agent is working…"))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func renderItem(item domain.Item, expanded bool, width int, st styles) string {
	switch item.Kind {
	case domain.ItemUserMessage:
		return st.userLabel.Render("YOU") + "\n" + wrapText(item.Text, width)
	case domain.ItemAssistantMessage:
		label := "ASSISTANT"
		if item.Status == domain.ItemStreaming {
			label = "ASSISTANT ⋯"
		}
		return st.agentLabel.Render(label) + "\n" + RenderMarkdown(item.Text, width, st)
	case domain.ItemReasoning:
		lines := countNonEmptyLines(item.Text)
		if !expanded {
			return st.muted.Render(fmt.Sprintf("▸ Reasoning (%d lines — Ctrl+O to expand)", lines))
		}
		return st.muted.Render("▾ Reasoning") + "\n" + st.toolBody.Render(wrapText(item.Text, max(20, width-2)))
	case domain.ItemToolCall, domain.ItemCommand:
		icon := statusIcon(item.Status)
		title := item.Name
		if title == "" {
			if item.Kind == domain.ItemCommand {
				title = "Command"
			} else {
				title = "Tool"
			}
		}
		summary := toolSummary(item)
		prefix := "▸"
		if expanded {
			prefix = "▾"
		}
		header := st.toolHeader.Render(fmt.Sprintf("%s %s %s %s", prefix, icon, title, summary))
		if !expanded {
			return header
		}
		var body strings.Builder
		if len(item.Input) > 0 {
			body.WriteString("input: ")
			body.WriteString(compactJSON(item.Input, 400))
			body.WriteString("\n")
		}
		if item.Text != "" {
			body.WriteString(truncateLines(item.Text, 40))
		}
		if item.ExitCode != nil {
			fmt.Fprintf(&body, "\nexit code: %d", *item.ExitCode)
		}
		if body.Len() == 0 {
			return header
		}
		return header + "\n" + st.toolBody.Render(strings.TrimSpace(body.String()))
	case domain.ItemFileChange:
		icon := statusIcon(item.Status)
		prefix := "▸"
		if expanded {
			prefix = "▾"
		}
		header := st.toolHeader.Render(fmt.Sprintf("%s %s Edit %s", prefix, icon, item.Path))
		if !expanded || item.Diff == "" {
			return header
		}
		return header + "\n" + RenderDiff(item.Diff, width-2, st)
	case domain.ItemPlan:
		return st.title.Render("PLAN") + "\n" + RenderMarkdown(item.Text, width, st)
	case domain.ItemDecision:
		return st.muted.Render(fmt.Sprintf("• Decision (%s): %s %s", item.Decision, item.Name, strings.TrimSpace(item.Text)))
	case domain.ItemError:
		return st.errText.Render("✕ Error: " + item.Text)
	case domain.ItemSubagent:
		return st.toolHeader.Render(fmt.Sprintf("◇ Subagent %s (%s)", item.Name, item.Status))
	case domain.ItemHook:
		return st.muted.Render(fmt.Sprintf("• Hook %s (%s)", item.Name, item.Outcome))
	default:
		return st.muted.Render(fmt.Sprintf("[%s] %s", item.Kind, item.Text))
	}
}

// RenderMarkdown performs lightweight, zero-bloat terminal Markdown rendering
// (headings, fenced code blocks, list items, wrapped paragraphs).
func RenderMarkdown(text string, width int, st styles) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	var out []string
	inCode := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCode = !inCode
			if inCode {
				lang := strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
				if lang != "" {
					out = append(out, st.muted.Render("── "+lang+" ──"))
				} else {
					out = append(out, st.muted.Render("──────"))
				}
			} else {
				out = append(out, st.muted.Render("──────"))
			}
			continue
		}
		if inCode {
			out = append(out, st.codeBlock.Render(line))
			continue
		}
		if strings.HasPrefix(trimmed, "### ") || strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "# ") {
			out = append(out, st.title.Render(strings.TrimLeft(trimmed, "# ")))
			continue
		}
		out = append(out, wrapText(line, width))
	}
	return strings.Join(out, "\n")
}

// RenderDiff highlights unified diff lines (+ green, - red, @@ cyan).
func RenderDiff(diff string, width int, st styles) string {
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	if len(lines) > 80 {
		lines = append(lines[:80], fmt.Sprintf("... (%d more diff lines)", len(lines)-80))
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---"):
			out = append(out, st.muted.Render("  "+line))
		case strings.HasPrefix(line, "@@"):
			out = append(out, st.diffHunk.Render("  "+line))
		case strings.HasPrefix(line, "+"):
			out = append(out, st.diffAdd.Render("  "+line))
		case strings.HasPrefix(line, "-"):
			out = append(out, st.diffDel.Render("  "+line))
		default:
			out = append(out, st.muted.Render("  "+line))
		}
	}
	return strings.Join(out, "\n")
}

func statusIcon(s domain.ItemStatus) string {
	switch s {
	case domain.ItemCompleted:
		return "✓"
	case domain.ItemFailed:
		return "✗"
	case domain.ItemStopped:
		return "■"
	default:
		return "⋯"
	}
}

func toolSummary(item domain.Item) string {
	if item.Path != "" {
		return item.Path
	}
	if len(item.Input) > 0 {
		var m map[string]any
		if json.Unmarshal(item.Input, &m) == nil {
			for _, key := range []string{"command", "file_path", "path", "pattern", "query", "url"} {
				if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
					return truncateOneLine(v, 64)
				}
			}
		}
	}
	if item.Text != "" {
		return truncateOneLine(item.Text, 64)
	}
	return ""
}

func truncateOneLine(s string, maxLen int) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen-1]) + "…"
}

func truncateLines(s string, maxLines int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= maxLines {
		return strings.Join(lines, "\n")
	}
	return strings.Join(lines[:maxLines], "\n") + fmt.Sprintf("\n… (%d more lines)", len(lines)-maxLines)
}

func compactJSON(raw json.RawMessage, limit int) string {
	s := strings.Join(strings.Fields(string(raw)), " ")
	if len(s) > limit {
		return s[:limit-1] + "…"
	}
	return s
}

func countNonEmptyLines(s string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	if n == 0 && s != "" {
		return 1
	}
	return n
}

func wrapText(s string, width int) string {
	if width <= 10 || len(s) <= width {
		return s
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		if len(para) <= width {
			out = append(out, para)
			continue
		}
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		cur := words[0]
		for _, w := range words[1:] {
			if len(cur)+1+len(w) > width {
				out = append(out, cur)
				cur = w
			} else {
				cur += " " + w
			}
		}
		out = append(out, cur)
	}
	return strings.Join(out, "\n")
}

// FormatRelativeTime prints a concise human relative age for session pickers.
func FormatRelativeTime(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

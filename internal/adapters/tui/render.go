package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// RenderTranscript renders the full scrollable conversation transcript for the
// active session, respecting per-item expand/collapse state.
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
	if len(tr.Items) == 0 {
		b.WriteString(st.muted.Render("No messages yet. Type a prompt below and press Enter."))
		return b.String()
	}
	for i, item := range tr.Items {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(renderItem(item, tr.IsExpanded(item.ID), width, st))
		b.WriteString("\n")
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

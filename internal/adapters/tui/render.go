package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/igorzygin/dsx/internal/app/remoteclient"
	"github.com/igorzygin/dsx/internal/domain"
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

// RenderOptions carries live animation and focus context into transcript rendering.
type RenderOptions struct {
	Spinner   string
	Elapsed   time.Duration
	FocusedID domain.ItemID
	FocusRow  *int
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
	if editTools[item.Name] || item.Decision == domain.DecisionDenied {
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

func transcriptEntries(tr *remoteclient.Transcript) []renderEntry {
	items := tr.Items
	if denied := tr.DeniedTools(); len(denied) > 0 {
		items = append([]domain.Item(nil), items...)
		for i := range items {
			if denied[items[i].ID] {
				items[i].Decision = domain.DecisionDenied
			}
		}
	}
	return groupTranscriptItems(items)
}

// CollapsibleIDs returns the ordered IDs of expandable transcript blocks.
func CollapsibleIDs(tr *remoteclient.Transcript) []domain.ItemID {
	if tr == nil {
		return nil
	}
	entries := transcriptEntries(tr)
	var out []domain.ItemID
	for _, e := range entries {
		if len(e.group) > 0 {
			out = append(out, e.item.ID)
			continue
		}
		switch e.item.Kind {
		case domain.ItemReasoning, domain.ItemToolCall, domain.ItemCommand, domain.ItemFileChange:
			out = append(out, e.item.ID)
		}
	}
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

func activeRunningLabel(tr *remoteclient.Transcript) string {
	if tr == nil {
		return "Agent is working…"
	}
	for i := len(tr.Items) - 1; i >= 0; i-- {
		it := tr.Items[i]
		if it.Status.Terminal() {
			continue
		}
		switch it.Kind {
		case domain.ItemCommand, domain.ItemToolCall:
			name := it.Name
			if name == "" {
				name = string(it.Kind)
			}
			if gist := toolSummary(it); gist != "" {
				return fmt.Sprintf("Running %s: %s", name, truncateVisual(gist, 48))
			}
			return "Running " + name + "…"
		case domain.ItemReasoning:
			return "Reasoning…"
		case domain.ItemAssistantMessage:
			if strings.TrimSpace(it.Text) != "" {
				return "Streaming response…"
			}
		}
	}
	return "Agent is working…"
}

// RenderTranscript renders the full scrollable conversation transcript using
// default RenderOptions (convenience wrapper used by tests and static previews).
func RenderTranscript(tr *remoteclient.Transcript, width int, st styles) string {
	return RenderTranscriptWithOptions(tr, width, st, RenderOptions{})
}

// RenderTranscriptWithOptions renders the transcript with live spinner, elapsed
// timer, per-block focus highlight, and DESIGN.md cards.
func RenderTranscriptWithOptions(tr *remoteclient.Transcript, width int, st styles, opts RenderOptions) string {
	if tr == nil {
		return ""
	}
	if width < 20 {
		width = 80
	}
	var b strings.Builder
	if tr.HasMoreHistory {
		b.WriteString(st.muted.Render(fmt.Sprintf("▲ Scroll up / PgUp to load earlier history (oldest seq %d)", tr.OldestSeq)))
		b.WriteString("\n\n")
	}

	entries := transcriptEntries(tr)
	if len(entries) == 0 {
		if tr.Session.Status == domain.StatusRunning {
			b.WriteString(renderWorkingIndicator(tr, opts, st))
		}
		return b.String()
	}

	for i, entry := range entries {
		if i > 0 {
			b.WriteString("\n")
		}
		focused := opts.FocusedID != "" && opts.FocusedID == entry.item.ID
		if focused && opts.FocusRow != nil {
			*opts.FocusRow = strings.Count(b.String(), "\n")
		}
		if len(entry.group) > 0 {
			expanded := tr.IsExpanded(entry.item.ID)
			summary := summarizeToolGroup(entry.group)
			if !expanded {
				line := "▸ " + summary
				if focused {
					b.WriteString(st.toolFocused.Render(line + "  [Enter expand]"))
				} else {
					b.WriteString(st.toolHeader.Render(line) + "  " + st.muted.Render("[Ctrl+O]"))
				}
				b.WriteString("\n")
				continue
			}
			hdr := "▾ " + summary
			if focused {
				b.WriteString(st.toolFocused.Render(hdr+"  [Enter collapse]") + "\n")
			} else {
				b.WriteString(st.toolHeader.Render(hdr) + "\n")
			}
			for _, member := range entry.group {
				b.WriteString(renderItem(member, true, false, width, st))
				b.WriteString("\n")
			}
			continue
		}
		b.WriteString(renderItem(entry.item, tr.IsExpanded(entry.item.ID), focused, width, st))
		b.WriteString("\n")
	}
	if tr.Session.Status == domain.StatusRunning {
		last := entries[len(entries)-1]
		if len(last.group) > 0 || last.item.Status.Terminal() {
			b.WriteString("\n" + renderWorkingIndicator(tr, opts, st))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func renderWorkingIndicator(tr *remoteclient.Transcript, opts RenderOptions, st styles) string {
	spin := opts.Spinner
	if spin == "" {
		spin = "⋯"
	}
	label := activeRunningLabel(tr)
	if opts.Elapsed >= time.Second {
		label = fmt.Sprintf("%s  (%s)", label, opts.Elapsed.Truncate(time.Second))
	}
	return st.badgeLive.Render(spin + " " + label)
}

func renderItem(item domain.Item, expanded, focused bool, width int, st styles) string {
	switch item.Kind {
	case domain.ItemUserMessage:
		body := st.userLabel.Render("YOU") + "\n" + wrapVisual(item.Text, max(20, width-4))
		return st.userCard.Width(max(20, width-1)).Render(body)
	case domain.ItemAssistantMessage:
		label := "ASSISTANT"
		if item.Status == domain.ItemStreaming {
			label = "ASSISTANT ⋯"
		}
		return st.agentLabel.Render(label) + "\n" + RenderMarkdown(item.Text, width, st)
	case domain.ItemReasoning:
		lines := countNonEmptyLines(item.Text)
		if !expanded {
			txt := fmt.Sprintf("▸ Reasoning (%d lines — Ctrl+O to expand)", lines)
			if focused {
				return st.toolFocused.Render(txt)
			}
			return st.muted.Render(txt)
		}
		hdr := st.muted.Render("▾ Reasoning")
		if focused {
			hdr = st.toolFocused.Render("▾ Reasoning")
		}
		return hdr + "\n" + st.toolBody.Render(wrapVisual(item.Text, max(20, width-4)))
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
		rawHdr := fmt.Sprintf("%s %s %s %s", prefix, icon, title, summary)
		if item.Decision == domain.DecisionDenied {
			rawHdr = fmt.Sprintf("%s Not run · %s %s", prefix, title, summary)
		}
		header := st.toolHeader.Render(truncateVisual(rawHdr, width))
		if focused {
			header = st.toolFocused.Render(truncateVisual(rawHdr, width))
		}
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
		diff := fileDiff(item)
		adds, dels := diffCounts(diff)
		stat := ""
		if adds > 0 || dels > 0 {
			stat = fmt.Sprintf("  %s %s", st.diffAdd.Render(fmt.Sprintf("+%d", adds)), st.diffDel.Render(fmt.Sprintf("-%d", dels)))
		}
		rawHdr := fmt.Sprintf("%s %s Edit %s", prefix, icon, item.Path)
		if item.Decision == domain.DecisionDenied {
			rawHdr = fmt.Sprintf("%s Not run · Edit %s", prefix, item.Path)
		}
		header := st.toolHeader.Render(rawHdr) + stat
		if focused {
			header = st.toolFocused.Render(rawHdr) + stat
		}
		if !expanded {
			return header
		}
		if diff == "" {
			return header + "\n" + st.muted.Render("Diff unavailable")
		}
		return header + "\n" + RenderDiff(diff, width-2, st)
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

// RenderDiff highlights unified diff lines (+ green, - red, @@ cyan).
func RenderDiff(diff string, width int, st styles) string {
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	if len(lines) > 120 {
		lines = append(lines[:120], fmt.Sprintf("… (%d more diff lines · Ctrl+G for full diff)", len(lines)-120))
	}
	return renderDiffLines(strings.Join(lines, "\n"), width, st)
}

func renderDiffLines(diff string, width int, st styles) string {
	lines := strings.Split(strings.TrimRight(diff, "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = ansi.Truncate(line, max(8, width-2), "…")
		switch {
		case strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "--- "):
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

func diffCounts(diff string) (adds, dels int) {
	for _, line := range strings.Split(diff, "\n") {
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++ ") {
			adds++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "--- ") {
			dels++
		}
	}
	return adds, dels
}

// DiffFile summarizes one modified file extracted from session file_change items.
type DiffFile struct {
	Path string
	Diff string
	Adds int
	Dels int
}

// DiffFiles collects unique file changes from the transcript (keeping latest diff per path).
func DiffFiles(tr *remoteclient.Transcript) []DiffFile {
	if tr == nil {
		return nil
	}
	var order []string
	byPath := map[string]DiffFile{}
	for _, it := range tr.Items {
		if it.Kind != domain.ItemFileChange || it.Path == "" || it.Decision == domain.DecisionDenied {
			continue
		}
		if _, ok := byPath[it.Path]; !ok {
			order = append(order, it.Path)
		}
		diff := fileDiff(it)
		if previous := byPath[it.Path]; diff == "" && previous.Diff != "" && it.Status != domain.ItemCompleted {
			continue
		}
		a, d := diffCounts(diff)
		byPath[it.Path] = DiffFile{Path: it.Path, Diff: diff, Adds: a, Dels: d}
	}
	out := make([]DiffFile, 0, len(order))
	for _, p := range order {
		out = append(out, byPath[p])
	}
	return out
}

// RenderSidebar renders the collapsible right-hand context panel (Goal, Todos,
// Usage, Quotas, Modified Files, and Remote Transport status).
func RenderSidebar(tr *remoteclient.Transcript, width, height int, st styles) string {
	innerW := max(14, width-4)
	var b strings.Builder
	b.WriteString(st.sectionHdr.Render("CONTEXT") + "   " + st.muted.Render("Ctrl+B") + "\n\n")
	if tr != nil {

		// Active Goal
		if tr.Goal != nil && tr.Goal.Objective != "" {
			b.WriteString(st.sectionHdr.Render("GOAL") + " " + st.muted.Render("("+string(tr.Goal.Status)+")") + "\n")
			b.WriteString(wrapVisual(truncateVisual(tr.Goal.Objective, innerW*3), innerW) + "\n\n")
		}

		// Todos
		if len(tr.Todos) > 0 {
			b.WriteString(st.sectionHdr.Render(fmt.Sprintf("TODOS (%d)", len(tr.Todos))) + "\n")
			for i, td := range tr.Todos {
				if i >= 6 {
					b.WriteString(st.muted.Render(fmt.Sprintf("… +%d more", len(tr.Todos)-i)) + "\n")
					break
				}
				mark := "○"
				switch td.Status {
				case "completed":
					mark = "✓"
				case "in_progress":
					mark = "●"
				}
				b.WriteString(truncateVisual(mark+" "+td.Content, innerW) + "\n")
			}
			b.WriteString("\n")
		}

		// Modified Files
		files := DiffFiles(tr)
		if len(files) > 0 {
			b.WriteString(st.sectionHdr.Render(fmt.Sprintf("FILES (%d)", len(files))) + " " + st.muted.Render("/diff") + "\n")
			for i, f := range files {
				if i >= 8 {
					b.WriteString(st.muted.Render(fmt.Sprintf("… +%d more", len(files)-i)) + "\n")
					break
				}
				b.WriteString(truncateVisual(f.Path, innerW-8) + " " + st.muted.Render(diffStat(f)) + "\n")
			}
		}
	}

	if tr != nil && tr.LastUsage != nil {
		b.WriteString("\n" + st.muted.Render(fmt.Sprintf("Tokens · %s in · %s out", compactTokens(tr.LastUsage.InputTokens), compactTokens(tr.LastUsage.OutputTokens))))
	}
	if tr != nil {
		if q, ok := tr.Quotas[tr.Session.Agent]; ok && len(q.Windows) > 0 {
			percent := int(q.Windows[0].UsedPct)
			b.WriteString("\n" + st.muted.Render(fmt.Sprintf("Quota · %d%% used", percent)))
			b.WriteString("\n" + renderQuotaBar(percent, min(14, innerW-2), st))
		}
	}
	content := strings.TrimRight(b.String(), "\n")
	lines := strings.Split(content, "\n")
	if height > 2 && len(lines) > height {
		lines = lines[:height]
		content = strings.Join(lines, "\n")
	}
	return st.sidebarBox.Width(width - 1).MaxWidth(width).Height(max(1, height)).MaxHeight(height).Render(content)
}

func renderQuotaBar(pct, barW int, st styles) string {
	if barW < 4 {
		barW = 4
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := pct * barW / 100
	bar := strings.Repeat("█", filled) + strings.Repeat("░", barW-filled)
	barStyle := st.badgeDirect
	if pct >= 85 {
		barStyle = st.badgeErr
	} else if pct >= 60 {
		barStyle = st.badgeWarn
	}
	return barStyle.Render(bar) + " " + st.muted.Render(fmt.Sprintf("%d%%", pct))
}

func compactTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d", n)
	}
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
					return truncateVisual(v, 64)
				}
			}
		}
	}
	if item.Text != "" {
		return truncateVisual(item.Text, 64)
	}
	return ""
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
	return truncateVisual(s, limit)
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

package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/igorzygin/dsx/internal/app/remoteclient"
)

type paletteAction struct {
	id       string
	title    string
	shortcut string
	category string
	cmd      remoteclient.LocalCommandKind
	focusBlk bool
}

func defaultPaletteActions() []paletteAction {
	return []paletteAction{
		{id: "session", title: "Switch session in current directory", shortcut: "/session", category: "Navigate", cmd: remoteclient.CmdSession},
		{id: "new", title: "New session in current directory", shortcut: "/new", category: "Session", cmd: remoteclient.CmdNew},
		{id: "folder", title: "Browse & switch remote directory", shortcut: "/folder", category: "Navigate", cmd: remoteclient.CmdFolder},
		{id: "server", title: "Switch or manage remote servers", shortcut: "/server", category: "Navigate", cmd: remoteclient.CmdServer},
		{id: "diff", title: "Inspect modified file diffs", shortcut: "Ctrl+G · /diff", category: "View", cmd: remoteclient.CmdDiff},
		{id: "sidebar", title: "Toggle context sidebar (goal, todos, usage)", shortcut: "Ctrl+B · /sidebar", category: "View", cmd: remoteclient.CmdSidebar},
		{id: "focus", title: "Focus & expand/collapse single tool block", shortcut: "Ctrl+T", category: "View", focusBlk: true},
		{id: "expand", title: "Expand all tool calls, reasoning & diffs", shortcut: "Ctrl+O · /expand", category: "View", cmd: remoteclient.CmdExpand},
		{id: "collapse", title: "Collapse all tool calls, reasoning & diffs", shortcut: "Ctrl+O · /collapse", category: "View", cmd: remoteclient.CmdCollapse},
		{id: "model", title: "Change model & reasoning effort", shortcut: "/model", category: "Session", cmd: remoteclient.CmdModel},
		{id: "mode", title: "Change permission mode", shortcut: "/mode", category: "Session", cmd: remoteclient.CmdMode},
		{id: "fork", title: "Fork current session", shortcut: "/fork", category: "Session", cmd: remoteclient.CmdFork},
		{id: "transport", title: "Transport & WebRTC diagnostics", shortcut: "/transport", category: "Network", cmd: remoteclient.CmdTransport},
		{id: "reconnect", title: "Reconnect transport & resync events", shortcut: "/reconnect", category: "Network", cmd: remoteclient.CmdReconnect},
		{id: "copy", title: "Copy last assistant response (OSC52)", shortcut: "/copy", category: "Edit", cmd: remoteclient.CmdCopy},
		{id: "mouse", title: "Toggle mouse scroll vs native text select", shortcut: "Alt+M · /mouse", category: "View", cmd: remoteclient.CmdMouse},
		{id: "help", title: "Show keybindings & slash commands", shortcut: "/help", category: "Help", cmd: remoteclient.CmdHelp},
		{id: "quit", title: "Quit dsx-tui", shortcut: "Ctrl+Q · /quit", category: "App", cmd: remoteclient.CmdQuit},
	}
}

func (m *Model) filteredPaletteActions() []paletteAction {
	all := defaultPaletteActions()
	q := strings.ToLower(strings.TrimSpace(m.paletteInput.Value()))
	if q == "" {
		return all
	}
	var out []paletteAction
	for _, a := range all {
		hay := strings.ToLower(a.title + " " + a.shortcut + " " + a.category + " " + a.id)
		if strings.Contains(hay, q) {
			out = append(out, a)
		}
	}
	return out
}

func (m *Model) openCommandPalette() tea.Cmd {
	m.modal = modalPalette
	m.paletteInput.SetValue("")
	m.paletteInput.Focus()
	m.paletteCursor = 0
	m.paletteScroll = 0
	return nil
}

func (m *Model) updatePaletteModal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	items := m.filteredPaletteActions()
	visible := max(4, min(12, m.height-12))
	switch msg.String() {
	case "esc":
		m.modal = modalNone
		m.paletteInput.Blur()
		return m, nil
	case "up", "ctrl+k":
		if m.paletteCursor > 0 {
			m.paletteCursor--
		}
		m.paletteScroll = adjustScroll(m.paletteScroll, m.paletteCursor, visible, len(items))
		return m, nil
	case "down", "ctrl+j":
		if m.paletteCursor < len(items)-1 {
			m.paletteCursor++
		}
		m.paletteScroll = adjustScroll(m.paletteScroll, m.paletteCursor, visible, len(items))
		return m, nil
	case "enter":
		m.modal = modalNone
		m.paletteInput.Blur()
		if len(items) == 0 || m.paletteCursor >= len(items) {
			return m, nil
		}
		act := items[m.paletteCursor]
		if act.focusBlk {
			m.enterBlockFocus()
			return m, nil
		}
		return m.execSlashCommand(remoteclient.SlashCommand{Kind: act.cmd})
	}
	var cmd tea.Cmd
	m.paletteInput, cmd = m.paletteInput.Update(msg)
	m.paletteCursor = 0
	m.paletteScroll = 0
	return m, cmd
}

func (m *Model) viewPaletteModal() string {
	items := m.filteredPaletteActions()
	visible := max(4, min(12, m.height-12))
	start := adjustScroll(m.paletteScroll, m.paletteCursor, visible, len(items))
	end := min(len(items), start+visible)

	modalW := max(24, min(m.width-4, 76))
	innerW := modalW - 6

	var b strings.Builder
	b.WriteString(m.styles.title.Render("Command Palette") + "\n")
	b.WriteString(m.paletteInput.View() + "\n")
	b.WriteString(m.styles.rule.Render(strings.Repeat("─", max(10, innerW))) + "\n")

	if len(items) == 0 {
		b.WriteString(m.styles.muted.Render("  No matching commands.") + "\n")
	} else {
		for i := start; i < end; i++ {
			a := items[i]
			cur := "  "
			if i == m.paletteCursor {
				cur = "▸ "
			}
			sc := a.shortcut
			titleW := max(16, innerW-lipgloss.Width(sc)-4)
			row := cur + padRight(truncateVisual(a.title, titleW), titleW) + "  " + m.styles.muted.Render(sc)
			if i == m.paletteCursor {
				b.WriteString(m.styles.selectedRow.Width(innerW).Render(cur+padRight(truncateVisual(a.title, titleW), titleW)+"  "+sc) + "\n")
			} else {
				b.WriteString(row + "\n")
			}
		}
	}
	b.WriteString("\n" + m.styles.muted.Render("Type to filter · ↑/↓ navigate · Enter run · Esc close"))
	return m.styles.modalBox.Width(modalW).Render(b.String())
}

// --- Built-in Diff Inspector Modal (/diff or Ctrl+G) ---

func (m *Model) openDiffModal() {
	m.diffFiles = DiffFiles(m.transcript)
	m.diffFileIdx = 0
	m.diffScroll = 0
	m.modal = modalDiff
}

func (m *Model) updateDiffModal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.modal = modalNone
		return m, nil
	case "n", "down", "j":
		if m.diffFileIdx < len(m.diffFiles)-1 {
			m.diffFileIdx++
			m.diffScroll = 0
		}
	case "p", "up", "k":
		if m.diffFileIdx > 0 {
			m.diffFileIdx--
			m.diffScroll = 0
		}
	case "pgdown", "ctrl+d", " ":
		m.diffScroll += max(5, (m.height-10)/2)
	case "pgup", "ctrl+u":
		m.diffScroll = max(0, m.diffScroll-max(5, (m.height-10)/2))
	}
	return m, nil
}

func (m *Model) viewDiffModal() string {
	modalW := max(24, min(m.width-2, 120))
	bodyH := max(2, m.height-9)
	inner := modalW - 4
	box := m.styles.modalBox.Padding(1, 1).Width(modalW)
	var b strings.Builder
	b.WriteString(m.styles.title.Render(fmt.Sprintf("Session Diff Inspector (%d files)", len(m.diffFiles))) + "\n\n")
	if len(m.diffFiles) == 0 {
		b.WriteString(m.styles.muted.Render("No file edits recorded in this session.") + "\n")
		b.WriteString(m.styles.muted.Render("Esc close"))
		return box.Render(b.String())
	}

	file := m.diffFiles[m.diffFileIdx]
	title := fmt.Sprintf("%d/%d  %s  %s", m.diffFileIdx+1, len(m.diffFiles), diffStat(file), file.Path)
	b.WriteString(m.styles.accent.Render(truncateVisual(title, inner)) + "\n")
	patch := renderDiffLines(file.Diff, inner, m.styles)
	if file.Diff == "" {
		patch = m.styles.muted.Render("Diff unavailable for this edit.")
	}
	lines := strings.Split(patch, "\n")
	m.diffScroll = min(m.diffScroll, max(0, len(lines)-bodyH))
	end := min(len(lines), m.diffScroll+bodyH)
	for _, line := range lines[m.diffScroll:end] {
		b.WriteString(line + "\n")
	}
	if len(lines) > bodyH {
		fmt.Fprintf(&b, "Lines %d–%d of %d\n", m.diffScroll+1, end, len(lines))
	}
	b.WriteString("\n" + m.styles.muted.Render("↑/↓ file · PgUp/PgDn diff · Esc close"))
	return box.Render(b.String())
}

func diffStat(f DiffFile) string {
	if f.Diff == "" {
		return "—"
	}
	return fmt.Sprintf("+%d -%d", f.Adds, f.Dels)
}

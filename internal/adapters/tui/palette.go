package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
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
		{id: "quit", title: "Quit chamber", shortcut: "Ctrl+Q · /quit", category: "App", cmd: remoteclient.CmdQuit},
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

	modalW := min(max(50, m.width-8), 76)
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
			row := cur + padRight(a.title, titleW) + "  " + m.styles.muted.Render(sc)
			if i == m.paletteCursor {
				b.WriteString(m.styles.selectedRow.Width(innerW).Render(cur+padRight(a.title, titleW)+"  "+sc) + "\n")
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
	modalW := min(max(56, m.width-4), 120)
	modalH := max(12, m.height-4)
	bodyH := max(6, modalH-6)

	var b strings.Builder
	b.WriteString(m.styles.title.Render(fmt.Sprintf("Session Diff Inspector (%d files)", len(m.diffFiles))) + "\n\n")
	if len(m.diffFiles) == 0 {
		b.WriteString(m.styles.muted.Render("No file edits recorded in this session yet.") + "\n\n")
		b.WriteString(m.styles.muted.Render("Esc close"))
		return m.styles.modalBox.Width(min(modalW, 64)).Render(b.String())
	}

	leftW := min(32, max(20, modalW/3))
	rightW := max(24, modalW-leftW-8)

	var left strings.Builder
	for i, f := range m.diffFiles {
		if i >= bodyH {
			break
		}
		cur := "  "
		if i == m.diffFileIdx {
			cur = "▸ "
		}
		stat := fmt.Sprintf("+%d -%d", f.Adds, f.Dels)
		nameW := max(8, leftW-lipgloss.Width(stat)-4)
		line := cur + padRight(f.Path, nameW) + " " + stat
		if i == m.diffFileIdx {
			left.WriteString(m.styles.selectedRow.Width(leftW).Render(line) + "\n")
		} else {
			left.WriteString(line + "\n")
		}
	}

	curFile := m.diffFiles[m.diffFileIdx]
	renderedDiff := RenderDiff(curFile.Diff, rightW, m.styles)
	diffLines := strings.Split(renderedDiff, "\n")
	maxScroll := max(0, len(diffLines)-bodyH)
	if m.diffScroll > maxScroll {
		m.diffScroll = maxScroll
	}
	end := min(len(diffLines), m.diffScroll+bodyH)
	var right strings.Builder
	right.WriteString(m.styles.accent.Render(truncateVisual(curFile.Path, rightW)) + "\n")
	for _, dl := range diffLines[m.diffScroll:end] {
		right.WriteString(truncateVisual(dl, rightW) + "\n")
	}

	leftCol := lipgloss.NewStyle().Width(leftW).Height(bodyH).Render(strings.TrimRight(left.String(), "\n"))
	rightCol := lipgloss.NewStyle().Width(rightW).Height(bodyH).PaddingLeft(2).Render(strings.TrimRight(right.String(), "\n"))
	b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, leftCol, rightCol) + "\n\n")
	b.WriteString(m.styles.muted.Render("n/p or ↑/↓ switch file · PgUp/PgDn or wheel scroll diff · Esc close"))
	return m.styles.modalBox.Width(modalW).Render(b.String())
}

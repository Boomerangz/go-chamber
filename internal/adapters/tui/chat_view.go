package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/igorzygin/dsx/internal/app/remoteclient"
	"github.com/igorzygin/dsx/internal/domain"
)

func (m *Model) viewChat() string {
	width := max(12, m.width)
	location := truncateVisual(m.profile.Name, 16)
	dir := remoteclient.ShortenPath(m.currentDir, m.remoteHome)
	if dir != "" {
		location += "  ·  " + dir
	}
	status := ""
	switch {
	case !m.transportStat.Connected:
		label := "Offline"
		if m.transportStat.Active == "reconnecting" || m.transportStat.Active == "connecting" {
			label = "Reconnecting…"
		}
		status = m.styles.badgeWarn.Render(label)
	case m.reqPanel.active:
		status = m.styles.badgeWarn.Render("Waiting for you")
	case m.transcript != nil:
		s := m.transcript.Session
		switch s.Status {
		case domain.StatusRunning:
			status = m.styles.badgeLive.Render("Working…")
		case domain.StatusInterrupted:
			status = m.styles.badgeWarn.Render("Interrupted")
		default:
			if s.Title == "" {
				status = m.styles.muted.Render("New session")
			} else {
				label := "Ready"
				if elapsed := m.transcript.LastTurnDuration; elapsed >= 100*time.Millisecond {
					label += " · " + elapsed.Round(100*time.Millisecond).String()
				}
				status = m.styles.muted.Render(label)
			}
		}
	}
	limit := max(4, width-lipgloss.Width(status)-4)
	if lipgloss.Width(location) > limit {
		name := truncateVisual(m.profile.Name, min(16, limit/2))
		location = name + "  ·  " + ansi.TruncateLeft(dir, max(4, lipgloss.Width(dir)-limit+lipgloss.Width(name)+6), "…")
	}
	header := m.styles.headerBar.BorderBottom(false).Width(width).MaxWidth(width).
		Render(joinLeftRight(m.styles.ink.Render(ansi.Truncate(location, limit, "…")), status, width-2))
	paneWidth := m.chatPaneWidth()
	body := m.chatDock()
	if m.emptyChat() && !m.showSidebar() {
		return header + "\n" + lipgloss.Place(width, max(0, m.height-1), lipgloss.Center, lipgloss.Center, body)
	}
	if m.viewport.Height > 0 {
		body = m.viewport.View() + "\n" + body
	}
	if m.showSidebar() {
		sidebar := m.renderContext(sidebarWidth, m.height-1)
		body = lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(paneWidth).MaxWidth(paneWidth).Render(body), sidebar)
	}
	return header + "\n" + body
}

func (m *Model) chatDock() string {
	paneW := m.chatPaneWidth()
	line := func(s string) string { return ansi.Truncate(s, paneW, "…") }
	if m.reqPanel.active {
		panel := m.reqPanel.View(paneW, max(6, m.height-3), m.styles)
		if m.errMsg != "" {
			panel += "\n" + line(m.styles.errText.Render("  "+m.errMsg))
		}
		return panel
	}

	var out []string
	if m.unseenNew {
		out = append(out, line(m.styles.badgeWarn.Render("  ↓ New messages · PgDn to follow")))
	}
	hint := "Ctrl+P commands · Ctrl+D quit"
	if m.composer.Value() != "" {
		hint = "Ctrl+C clear · Ctrl+P commands"
	}
	switch {
	case m.blockFocusMode:
		hint = "↑/↓ block · Enter toggle · Esc back"
	case m.sending:
		hint = "Sending…"
	case m.compActive && len(m.compItems) > 0:
		n := len(m.compItems)
		visible := min(n, 8, max(1, m.height-m.composer.Height()-8))
		start := adjustScroll(max(0, m.compCursor-visible/2), m.compCursor, visible, n)
		popWidth := min(paneW, 74)
		var rows []string
		for i := start; i < start+visible; i++ {
			item := m.compItems[i]
			label := "  " + item.label
			if i == m.compCursor {
				label = "▸ " + item.label
			}
			row := ansi.Truncate(label+"  "+item.desc, popWidth-4, "…")
			if i == m.compCursor {
				row = m.styles.selectedRow.Width(popWidth - 4).Render(row)
			}
			rows = append(rows, row)
		}
		out = append(out, m.styles.popupBox.Width(popWidth-2).Render(strings.Join(rows, "\n")))
		hint = fmt.Sprintf("↑/↓ %d/%d · Enter select · Tab complete · Esc close", m.compCursor+1, n)
		if m.compKind == "/" && m.completionRuns() {
			hint = fmt.Sprintf("↑/↓ %d/%d · Enter run · Tab complete · Esc close", m.compCursor+1, n)
		}
	case m.transcript != nil && m.transcript.Session.Status == domain.StatusRunning:
		hint = "Enter steer · Ctrl+C interrupt"
	}

	composer := m.styles.composerBox
	if m.transcript != nil && m.transcript.Session.Status == domain.StatusRunning {
		composer = m.styles.composerSteer
	}
	out = append(out, composer.Width(paneW).MaxWidth(paneW).Render(m.composer.View()))
	status := ""
	if m.transcript != nil {
		s := m.transcript.Session
		mode := firstNonEmpty(s.PermissionMode, "Default permissions")
		model := firstNonEmpty(s.Model, "Default model")
		if s.Effort != "" {
			model += " (" + s.Effort + ")"
		}
		status = mode + " · " + string(s.Agent) + " · " + model
	}
	if status == "" || lipgloss.Width(hint) > paneW/2 {
		out = append(out, m.styles.statusLine.Width(paneW).Render(ansi.Truncate(hint, max(1, paneW-2), "…")))
	} else {
		out = append(out, m.styles.statusLine.Width(paneW).Render(joinLeftRight(
			ansi.Truncate(status, max(1, paneW-lipgloss.Width(hint)-4), "…"), hint, paneW-2)))
	}
	switch {
	case m.sendErr != nil:
		out = append(out, line(m.styles.errText.Render("  Send unconfirmed · "+shortSendError(m.sendErr))))
		out = append(out, line(m.styles.muted.Render("  Enter retry · Ctrl+E details")))
	case m.errMsg != "":
		out = append(out, line(m.styles.errText.Render("  "+m.errMsg)))
	case m.notice != "":
		out = append(out, line(m.styles.muted.Render("  "+m.notice)))
	}
	return strings.Join(out, "\n")
}

func (m *Model) completionRuns() bool {
	if len(m.compItems) == 0 {
		return false
	}
	selected := m.compItems[m.compCursor].value
	cmd := remoteclient.ParseSlashCommand(selected)
	// Commands with args can still be entered manually or completed via Tab.
	return cmd.Kind != remoteclient.CmdNone && (len(m.compItems) == 1 || m.compCursor > 0 || m.composer.Value() == selected)
}

func (m *Model) renderContext(width, height int) string {
	return RenderSidebar(m.transcript, width, height, m.styles)
}

// Keep the surrounding chat visible while browsing commands.
func (m *Model) overlayChat(dialog string) string {
	chat, box := strings.Split(m.viewChat(), "\n"), strings.Split(dialog, "\n")
	w := lipgloss.Width(dialog)
	x, y := max(0, (m.width-w)/2), max(0, (len(chat)-len(box))/2)
	for i, row := range box {
		if y+i >= len(chat) {
			break
		}
		bg := chat[y+i]
		left := lipgloss.NewStyle().Width(x).Render(ansi.Cut(bg, 0, x))
		chat[y+i] = left + lipgloss.NewStyle().Width(w).Render(row) + ansi.Cut(bg, x+w, m.width)
	}
	return strings.Join(chat, "\n")
}

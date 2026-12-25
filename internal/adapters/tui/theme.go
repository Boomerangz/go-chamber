// Package tui implements the full-screen Bubble Tea terminal interface for
// the standalone remote dsx-tui CLI client, styled with dsx's DESIGN.md
// warm-paper / warm-charcoal editorial palette.
package tui

import (
	"fmt"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/igorzygin/dsx/internal/app/remoteclient"
)

type styles struct {
	// Surfaces & layout chrome
	headerBar  lipgloss.Style
	headerSub  lipgloss.Style
	footerBar  lipgloss.Style
	sidebarBox lipgloss.Style
	modalBox   lipgloss.Style
	popupBox   lipgloss.Style
	toastPill  lipgloss.Style

	// Transport & status badges
	badgeDirect lipgloss.Style
	badgeRelay  lipgloss.Style
	badgeHTTP   lipgloss.Style
	badgeWarn   lipgloss.Style
	badgeErr    lipgloss.Style
	badgeLive   lipgloss.Style

	// Typography & list states
	title       lipgloss.Style
	sectionHdr  lipgloss.Style
	ink         lipgloss.Style
	muted       lipgloss.Style
	subtle      lipgloss.Style
	accent      lipgloss.Style
	selectedRow lipgloss.Style
	selected    lipgloss.Style
	errText     lipgloss.Style

	// Transcript items
	userCard      lipgloss.Style
	userLabel     lipgloss.Style
	agentLabel    lipgloss.Style
	toolHeader    lipgloss.Style
	toolFocused   lipgloss.Style
	toolBody      lipgloss.Style
	diffAdd       lipgloss.Style
	diffDel       lipgloss.Style
	diffHunk      lipgloss.Style
	codeHeader    lipgloss.Style
	codeBlock     lipgloss.Style
	inlineCode    lipgloss.Style
	blockquote    lipgloss.Style
	bold          lipgloss.Style
	italic        lipgloss.Style
	rule          lipgloss.Style
	reqBox        lipgloss.Style
	composerBox   lipgloss.Style
	composerSteer lipgloss.Style
	statusLine    lipgloss.Style
}

func defaultStyles() styles {
	// Exact palette tokens from DESIGN.md (warm paper light / warm charcoal dark).
	surface := lipgloss.AdaptiveColor{Light: "#f1efea", Dark: "#1b1a17"}
	surfaceAlt := lipgloss.AdaptiveColor{Light: "#e7e4dd", Dark: "#23211e"}
	ink := lipgloss.AdaptiveColor{Light: "#2c2b27", Dark: "#d4cfc4"}
	ink2 := lipgloss.AdaptiveColor{Light: "#57554e", Dark: "#a7a297"}
	ink3 := lipgloss.AdaptiveColor{Light: "#68655e", Dark: "#8d887e"}
	rule := lipgloss.AdaptiveColor{Light: "#e4e0d9", Dark: "#2a2825"}
	ruleStrong := lipgloss.AdaptiveColor{Light: "#8c8780", Dark: "#6b665e"}
	act := lipgloss.AdaptiveColor{Light: "#3550b8", Dark: "#9aa8e6"}
	req := lipgloss.AdaptiveColor{Light: "#8f5200", Dark: "#e3a33a"}
	bad := lipgloss.AdaptiveColor{Light: "#b3261e", Dark: "#f07a6a"}
	good := lipgloss.AdaptiveColor{Light: "#1b7a3d", Dark: "#5bd68a"}
	cyan := lipgloss.AdaptiveColor{Light: "#0e7490", Dark: "#5ce1e6"}

	return styles{
		headerBar: lipgloss.NewStyle().
			Background(surface).
			Foreground(ink).
			Padding(0, 1).
			BorderBottom(true).
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(rule),
		headerSub: lipgloss.NewStyle().
			Foreground(ink2),
		footerBar: lipgloss.NewStyle().
			Background(surface).
			Foreground(ink3).
			Padding(0, 1),
		sidebarBox: lipgloss.NewStyle().
			Background(surface).
			Foreground(ink).
			BorderLeft(true).
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(rule).
			Padding(0, 1),
		modalBox: lipgloss.NewStyle().
			Background(surface).
			Foreground(ink).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(act).
			Padding(1, 2),
		popupBox: lipgloss.NewStyle().
			Background(surface).
			Foreground(ink).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ruleStrong).
			Padding(0, 1),
		toastPill: lipgloss.NewStyle().
			Background(surfaceAlt).
			Foreground(act).
			Bold(true).
			Padding(0, 1),

		badgeDirect: lipgloss.NewStyle().Foreground(good).Bold(true),
		badgeRelay:  lipgloss.NewStyle().Foreground(cyan).Bold(true),
		badgeHTTP:   lipgloss.NewStyle().Foreground(req).Bold(true),
		badgeWarn:   lipgloss.NewStyle().Foreground(req).Bold(true),
		badgeErr:    lipgloss.NewStyle().Foreground(bad).Bold(true),
		badgeLive:   lipgloss.NewStyle().Foreground(act).Bold(true),

		title:      lipgloss.NewStyle().Bold(true).Foreground(act),
		sectionHdr: lipgloss.NewStyle().Bold(true).Foreground(ink2),
		ink:        lipgloss.NewStyle().Foreground(ink),
		muted:      lipgloss.NewStyle().Foreground(ink3),
		subtle:     lipgloss.NewStyle().Foreground(ink2),
		accent:     lipgloss.NewStyle().Foreground(act).Bold(true),
		selectedRow: lipgloss.NewStyle().
			Background(surfaceAlt).
			Foreground(act).
			Bold(true),
		selected: lipgloss.NewStyle().Bold(true).Foreground(act),
		errText:  lipgloss.NewStyle().Foreground(bad).Bold(true),

		userCard: lipgloss.NewStyle().
			Background(surfaceAlt).
			Foreground(ink).
			BorderLeft(true).
			BorderStyle(lipgloss.ThickBorder()).
			BorderForeground(act).
			Padding(0, 1),
		userLabel:  lipgloss.NewStyle().Bold(true).Foreground(act),
		agentLabel: lipgloss.NewStyle().Bold(true).Foreground(good),
		toolHeader: lipgloss.NewStyle().Foreground(cyan),
		toolFocused: lipgloss.NewStyle().
			Background(surfaceAlt).
			Foreground(act).
			Bold(true),
		toolBody: lipgloss.NewStyle().
			Foreground(ink2).
			BorderLeft(true).
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(rule).
			PaddingLeft(1).
			MarginLeft(1),
		diffAdd: lipgloss.NewStyle().Foreground(good),
		diffDel: lipgloss.NewStyle().Foreground(bad),
		diffHunk: lipgloss.NewStyle().
			Foreground(cyan).
			Bold(true),
		codeHeader: lipgloss.NewStyle().
			Background(surfaceAlt).
			Foreground(ink2).
			Padding(0, 1),
		codeBlock: lipgloss.NewStyle().
			Background(surface).
			Foreground(ink).
			Padding(0, 1),
		inlineCode: lipgloss.NewStyle().
			Background(surfaceAlt).
			Foreground(act),
		blockquote: lipgloss.NewStyle().
			Foreground(ink2).
			Italic(true).
			BorderLeft(true).
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(ruleStrong).
			PaddingLeft(1),
		bold:   lipgloss.NewStyle().Bold(true).Foreground(ink),
		italic: lipgloss.NewStyle().Italic(true).Foreground(ink2),
		rule:   lipgloss.NewStyle().Foreground(ruleStrong),
		reqBox: lipgloss.NewStyle().
			Background(surface).
			Foreground(ink).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(req).
			Padding(0, 1),
		composerBox: lipgloss.NewStyle().
			Background(surfaceAlt).
			Foreground(ink).
			BorderLeft(true).
			BorderStyle(lipgloss.ThickBorder()).
			BorderForeground(act).
			Padding(0, 1),
		composerSteer: lipgloss.NewStyle().
			Background(surfaceAlt).
			Foreground(ink).
			BorderLeft(true).
			BorderStyle(lipgloss.ThickBorder()).
			BorderForeground(req).
			Padding(0, 1),
		statusLine: lipgloss.NewStyle().Foreground(ink3).Padding(0, 1),
	}
}

// FormatTransportBadge formats a compact transport indicator for the header bar.
func FormatTransportBadge(st remoteclient.TransportStatus, s styles) string {
	rtt := ""
	if st.RTT > 0 {
		rtt = fmt.Sprintf(" %dms", st.RTT.Round(time.Millisecond).Milliseconds())
	}
	switch st.Active {
	case "webrtc":
		if st.Route == "relay" {
			return s.badgeRelay.Render("RTC relay" + rtt)
		}
		return s.badgeDirect.Render("RTC direct" + rtt)
	case "http":
		if st.Connected {
			return s.badgeHTTP.Render("WS" + rtt)
		}
		return s.badgeWarn.Render("HTTP")
	case "reconnecting":
		return s.badgeErr.Render("reconnecting…")
	case "connecting":
		return s.badgeWarn.Render("connecting…")
	default:
		return s.badgeErr.Render("disconnected")
	}
}

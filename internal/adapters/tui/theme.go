// Package tui implements the full-screen Bubble Tea terminal interface for
// the standalone remote chamber CLI client.
package tui

import (
	"fmt"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
)

type styles struct {
	headerBar     lipgloss.Style
	headerSub     lipgloss.Style
	badgeDirect   lipgloss.Style
	badgeRelay    lipgloss.Style
	badgeHTTP     lipgloss.Style
	badgeWarn     lipgloss.Style
	badgeErr      lipgloss.Style
	title         lipgloss.Style
	muted         lipgloss.Style
	accent        lipgloss.Style
	selected      lipgloss.Style
	userLabel     lipgloss.Style
	agentLabel    lipgloss.Style
	toolHeader    lipgloss.Style
	toolBody      lipgloss.Style
	diffAdd       lipgloss.Style
	diffDel       lipgloss.Style
	diffHunk      lipgloss.Style
	codeBlock     lipgloss.Style
	reqBox        lipgloss.Style
	modalBox      lipgloss.Style
	composerBox   lipgloss.Style
	composerSteer lipgloss.Style
	popupBox      lipgloss.Style
	errText       lipgloss.Style
	statusLine    lipgloss.Style
}

func defaultStyles() styles {
	border := lipgloss.AdaptiveColor{Light: "#8c8c86", Dark: "#5e6066"}
	accent := lipgloss.AdaptiveColor{Light: "#2433d6", Dark: "#8c98ff"}
	muted := lipgloss.AdaptiveColor{Light: "#66686e", Dark: "#8d8f95"}
	good := lipgloss.AdaptiveColor{Light: "#1b7a3d", Dark: "#5bd68a"}
	cyan := lipgloss.AdaptiveColor{Light: "#0e7490", Dark: "#5ce1e6"}
	warn := lipgloss.AdaptiveColor{Light: "#a16207", Dark: "#facc15"}
	bad := lipgloss.AdaptiveColor{Light: "#b3261e", Dark: "#f07a6a"}

	return styles{
		headerBar: lipgloss.NewStyle().
			Bold(true).
			Padding(0, 1).
			BorderBottom(true).
			BorderStyle(lipgloss.NormalBorder()).
			BorderForeground(border),
		headerSub:   lipgloss.NewStyle().Foreground(muted),
		badgeDirect: lipgloss.NewStyle().Foreground(good).Bold(true),
		badgeRelay:  lipgloss.NewStyle().Foreground(cyan).Bold(true),
		badgeHTTP:   lipgloss.NewStyle().Foreground(warn).Bold(true),
		badgeWarn:   lipgloss.NewStyle().Foreground(warn),
		badgeErr:    lipgloss.NewStyle().Foreground(bad).Bold(true),
		title:       lipgloss.NewStyle().Bold(true).Foreground(accent),
		muted:       lipgloss.NewStyle().Foreground(muted),
		accent:      lipgloss.NewStyle().Foreground(accent).Bold(true),
		selected:    lipgloss.NewStyle().Bold(true).Foreground(accent),
		userLabel:   lipgloss.NewStyle().Bold(true).Foreground(accent),
		agentLabel:  lipgloss.NewStyle().Bold(true).Foreground(good),
		toolHeader:  lipgloss.NewStyle().Foreground(cyan),
		toolBody:    lipgloss.NewStyle().Foreground(muted).PaddingLeft(2),
		diffAdd:     lipgloss.NewStyle().Foreground(good),
		diffDel:     lipgloss.NewStyle().Foreground(bad),
		diffHunk:    lipgloss.NewStyle().Foreground(cyan),
		codeBlock:   lipgloss.NewStyle().Foreground(muted).PaddingLeft(2),
		reqBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(warn).
			Padding(0, 1),
		modalBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(accent).
			Padding(1, 2),
		composerBox: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(border).
			Padding(0, 1),
		composerSteer: lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(warn).
			Padding(0, 1),
		popupBox: lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(border).
			Padding(0, 1),
		errText:    lipgloss.NewStyle().Foreground(bad),
		statusLine: lipgloss.NewStyle().Foreground(muted).Padding(0, 1),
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

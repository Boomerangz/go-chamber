package remoteclient

import (
	"path"
	"slices"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// RecentFolder summarizes a remote directory with live session/request counts.
type RecentFolder struct {
	Path            string
	SessionCount    int
	RunningCount    int
	PendingRequests int
	LastActive      time.Time
}

// SummarizeRecentFolders combines session folders, pending requests, and locally
// remembered recent directories into a sorted list for the Folder Picker.
func SummarizeRecentFolders(sessions []domain.SessionSnapshot, pending []domain.Request, localRecents []string) []RecentFolder {
	byPath := make(map[string]*RecentFolder)
	sessCwd := make(map[domain.SessionID]string, len(sessions))

	for _, s := range sessions {
		if !s.ArchivedAt.IsZero() || s.Cwd == "" {
			continue
		}
		cwd := path.Clean(s.Cwd)
		sessCwd[s.ID] = cwd
		rf := byPath[cwd]
		if rf == nil {
			rf = &RecentFolder{Path: cwd}
			byPath[cwd] = rf
		}
		rf.SessionCount++
		if s.Status == domain.StatusRunning {
			rf.RunningCount++
		}
		ts := s.ActiveAt
		if ts.IsZero() {
			ts = s.CreatedAt
		}
		if ts.After(rf.LastActive) {
			rf.LastActive = ts
		}
	}
	for _, r := range pending {
		if r.State != domain.RequestPending {
			continue
		}
		if cwd, ok := sessCwd[r.SessionID]; ok {
			if rf := byPath[cwd]; rf != nil {
				rf.PendingRequests++
			}
		}
	}
	for _, dir := range localRecents {
		if dir == "" {
			continue
		}
		cwd := path.Clean(dir)
		if _, ok := byPath[cwd]; !ok {
			byPath[cwd] = &RecentFolder{Path: cwd}
		}
	}

	out := make([]RecentFolder, 0, len(byPath))
	for _, rf := range byPath {
		out = append(out, *rf)
	}
	slices.SortFunc(out, func(a, b RecentFolder) int {
		if a.PendingRequests != b.PendingRequests {
			if a.PendingRequests > b.PendingRequests {
				return -1
			}
			return 1
		}
		if a.RunningCount != b.RunningCount {
			if a.RunningCount > b.RunningCount {
				return -1
			}
			return 1
		}
		if !a.LastActive.Equal(b.LastActive) {
			if a.LastActive.After(b.LastActive) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out
}

// FilterSessionsForFolder returns sessions belonging to cwd (optionally
// including archived sessions and matching a case-insensitive query), sorted by
// pinned first, then most recently active.
func FilterSessionsForFolder(sessions []domain.SessionSnapshot, cwd string, includeArchived bool, query string) []domain.SessionSnapshot {
	target := path.Clean(cwd)
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]domain.SessionSnapshot, 0)
	for _, s := range sessions {
		if path.Clean(s.Cwd) != target {
			continue
		}
		if !includeArchived && !s.ArchivedAt.IsZero() {
			continue
		}
		if q != "" {
			hay := strings.ToLower(s.Title + " " + string(s.ID) + " " + string(s.Agent) + " " + s.Model)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b domain.SessionSnapshot) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		ta, tb := a.ActiveAt, b.ActiveAt
		if ta.IsZero() {
			ta = a.CreatedAt
		}
		if tb.IsZero() {
			tb = b.CreatedAt
		}
		if !ta.Equal(tb) {
			if ta.After(tb) {
				return -1
			}
			return 1
		}
		return strings.Compare(string(a.ID), string(b.ID))
	})
	return out
}

// ShortenPath replaces a leading remote home directory with "~".
func ShortenPath(p, home string) string {
	if p == "" {
		return ""
	}
	clean := path.Clean(p)
	if home == "" {
		return clean
	}
	cleanHome := path.Clean(home)
	if clean == cleanHome {
		return "~"
	}
	if strings.HasPrefix(clean, cleanHome+"/") {
		return "~" + clean[len(cleanHome):]
	}
	return clean
}

// LocalCommandKind identifies built-in client slash commands handled locally.
type LocalCommandKind string

const (
	CmdNone      LocalCommandKind = ""
	CmdServer    LocalCommandKind = "server"
	CmdFolder    LocalCommandKind = "folder"
	CmdSession   LocalCommandKind = "session"
	CmdNew       LocalCommandKind = "new"
	CmdFork      LocalCommandKind = "fork"
	CmdModel     LocalCommandKind = "model"
	CmdMode      LocalCommandKind = "mode"
	CmdTransport LocalCommandKind = "transport"
	CmdReconnect LocalCommandKind = "reconnect"
	CmdExpand    LocalCommandKind = "expand"
	CmdCollapse  LocalCommandKind = "collapse"
	CmdCopy      LocalCommandKind = "copy"
	CmdDiff      LocalCommandKind = "diff"
	CmdSidebar   LocalCommandKind = "sidebar"
	CmdPalette   LocalCommandKind = "palette"
	CmdMouse     LocalCommandKind = "mouse"
	CmdHelp      LocalCommandKind = "help"
	CmdQuit      LocalCommandKind = "quit"
)

// SlashCommand is the parsed local command (Kind == CmdNone means forward raw
// text to the remote agent).
type SlashCommand struct {
	Kind LocalCommandKind
	Args string
}

// LocalSlashCommands lists all built-in client commands with short descriptions
// for autocomplete and /help.
var LocalSlashCommands = []struct {
	Name        string
	Description string
}{
	{"server", "Switch or configure remote servers"},
	{"folder", "Browse and switch remote directory"},
	{"session", "Switch to another session in current directory"},
	{"new", "Create a new session in current directory"},
	{"fork", "Fork the current session"},
	{"model", "Change model and reasoning effort"},
	{"mode", "Change permission mode"},
	{"transport", "Inspect or switch transport (auto/webrtc/http)"},
	{"reconnect", "Reconnect transport and resync events"},
	{"expand", "Expand all tool calls, reasoning, and diffs"},
	{"collapse", "Collapse all tool calls, reasoning, and diffs"},
	{"copy", "Copy last assistant response to clipboard/osc52"},
	{"diff", "Inspect file diffs modified in this session"},
	{"sidebar", "Toggle context sidebar (goal, todos, usage, files)"},
	{"palette", "Open searchable command palette (Ctrl+P)"},
	{"mouse", "Toggle mouse scroll capture vs native text selection"},
	{"help", "Show keybindings and commands"},
	{"quit", "Exit chamber"},
}

// ParseSlashCommand recognizes local client commands. Unknown /commands return
// CmdNone so they are sent directly to the remote agent (e.g. /compact, /plan).
func ParseSlashCommand(input string) SlashCommand {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return SlashCommand{}
	}
	rest := trimmed[1:]
	name, args, _ := strings.Cut(rest, " ")
	args = strings.TrimSpace(args)
	switch strings.ToLower(name) {
	case "server", "servers":
		return SlashCommand{Kind: CmdServer, Args: args}
	case "folder", "dir", "cd":
		return SlashCommand{Kind: CmdFolder, Args: args}
	case "session", "sessions":
		return SlashCommand{Kind: CmdSession, Args: args}
	case "new":
		return SlashCommand{Kind: CmdNew, Args: args}
	case "fork":
		return SlashCommand{Kind: CmdFork, Args: args}
	case "model":
		return SlashCommand{Kind: CmdModel, Args: args}
	case "mode", "permission", "permissions":
		return SlashCommand{Kind: CmdMode, Args: args}
	case "transport", "rtc":
		return SlashCommand{Kind: CmdTransport, Args: args}
	case "reconnect":
		return SlashCommand{Kind: CmdReconnect, Args: args}
	case "expand":
		return SlashCommand{Kind: CmdExpand, Args: args}
	case "collapse":
		return SlashCommand{Kind: CmdCollapse, Args: args}
	case "copy":
		return SlashCommand{Kind: CmdCopy, Args: args}
	case "diff", "changes":
		return SlashCommand{Kind: CmdDiff, Args: args}
	case "sidebar", "context":
		return SlashCommand{Kind: CmdSidebar, Args: args}
	case "palette", "commands":
		return SlashCommand{Kind: CmdPalette, Args: args}
	case "mouse":
		return SlashCommand{Kind: CmdMouse, Args: args}
	case "help", "?":
		return SlashCommand{Kind: CmdHelp, Args: args}
	case "quit", "exit", "q":
		return SlashCommand{Kind: CmdQuit, Args: args}
	default:
		return SlashCommand{}
	}
}

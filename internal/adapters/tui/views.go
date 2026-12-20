package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// --- Screen Update Handlers ---

func (m *Model) updateSetup(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if len(m.cfg.Servers) > 0 {
			m.screen = screenServers
			m.serverNames = m.cfg.ServerNames()
		}
		return m, nil
	case "tab", "down":
		m.setupInputs[m.setupFocus].Blur()
		m.setupFocus = (m.setupFocus + 1) % len(m.setupInputs)
		m.setupInputs[m.setupFocus].Focus()
		return m, nil
	case "shift+tab", "up":
		m.setupInputs[m.setupFocus].Blur()
		m.setupFocus = (m.setupFocus - 1 + len(m.setupInputs)) % len(m.setupInputs)
		m.setupInputs[m.setupFocus].Focus()
		return m, nil
	case "enter":
		if m.setupFocus < len(m.setupInputs)-1 {
			m.setupInputs[m.setupFocus].Blur()
			m.setupFocus++
			m.setupInputs[m.setupFocus].Focus()
			return m, nil
		}
		tokVal := strings.TrimSpace(m.setupInputs[2].Value())
		p := remoteclient.ServerProfile{
			Name:         strings.TrimSpace(m.setupInputs[0].Value()),
			URL:          strings.TrimSpace(m.setupInputs[1].Value()),
			Transport:    remoteclient.TransportMode(strings.TrimSpace(m.setupInputs[3].Value())),
			SignalingURL: strings.TrimSpace(m.setupInputs[4].Value()),
		}
		if strings.HasPrefix(tokVal, "/") || strings.HasPrefix(tokVal, "~") {
			p.TokenFile = tokVal
		} else {
			p.Token = tokVal
		}
		if err := m.cfg.UpsertServer(p); err != nil {
			m.setupErr = err.Error()
			return m, nil
		}
		if err := m.opts.Store.SaveConfig(m.cfg); err != nil {
			m.setupErr = err.Error()
			return m, nil
		}
		m.serverNames = m.cfg.ServerNames()
		m.screen = screenConnecting
		m.connectStart = time.Now()
		m.connectingMsg = fmt.Sprintf("Connecting to %s (%s)…", p.Name, p.EffectiveTransport())
		return m, tea.Batch(m.connectCmd(p), m.spinner.Tick)
	}
	var cmd tea.Cmd
	m.setupInputs[m.setupFocus], cmd = m.setupInputs[m.setupFocus].Update(msg)
	return m, cmd
}

func (m *Model) updateServers(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		if m.backend != nil {
			if m.prevScreen != screenServers && m.prevScreen != screenConnecting {
				m.screen = m.prevScreen
			} else {
				m.screen = screenFolders
			}
		}
		return m, nil
	case "up", "k":
		if m.serverCursor > 0 {
			m.serverCursor--
		}
	case "down", "j":
		if m.serverCursor < len(m.serverNames)-1 {
			m.serverCursor++
		}
	case "a":
		m.initSetupInputs(remoteclient.ServerProfile{Transport: remoteclient.TransportAuto})
		m.screen = screenSetup
		return m, textinput.Blink
	case "d":
		if len(m.serverNames) > 0 {
			name := m.serverNames[m.serverCursor]
			if err := m.cfg.RemoveServer(name); err == nil {
				_ = m.opts.Store.SaveConfig(m.cfg)
				m.serverNames = m.cfg.ServerNames()
				if m.serverCursor >= len(m.serverNames) && m.serverCursor > 0 {
					m.serverCursor--
				}
			}
		}
	case "enter":
		if len(m.serverNames) == 0 {
			return m, nil
		}
		p, err := m.cfg.GetServer(m.serverNames[m.serverCursor])
		if err != nil {
			m.errMsg = err.Error()
			return m, nil
		}
		m.transcript = nil
		m.screen = screenConnecting
		m.connectStart = time.Now()
		m.connectingMsg = fmt.Sprintf("Connecting to %s (%s)…", p.Name, p.EffectiveTransport())
		return m, tea.Batch(m.connectCmd(p), m.spinner.Tick)
	}
	return m, nil
}

func (m *Model) updateFolders(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.pathInputMode {
		switch msg.String() {
		case "esc":
			m.pathInputMode = false
			m.pathInput.Blur()
			return m, nil
		case "enter":
			target := strings.TrimSpace(m.pathInput.Value())
			m.pathInputMode = false
			m.pathInput.Blur()
			if target != "" {
				return m, m.loadFoldersCmd(target)
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.pathInput, cmd = m.pathInput.Update(msg)
		return m, cmd
	}

	if m.folderFilterOn {
		switch msg.String() {
		case "esc":
			m.folderFilterOn = false
			m.folderFilter.Blur()
			return m, nil
		case "up":
			if m.folderCursor > 0 {
				m.folderCursor--
			}
			m.syncFolderScroll()
			return m, nil
		case "down":
			if m.folderCursor < m.folderItemCount()-1 {
				m.folderCursor++
			}
			m.syncFolderScroll()
			return m, nil
		case "enter":
			m.folderFilterOn = false
			m.folderFilter.Blur()
			return m.activateSelectedFolder()
		}
		var cmd tea.Cmd
		m.folderFilter, cmd = m.folderFilter.Update(msg)
		m.folderCursor = 0
		m.folderScroll = 0
		return m, cmd
	}

	switch msg.String() {
	case "esc":
		if m.transcript != nil {
			m.screen = screenChat
			m.syncChatLayout()
		}
		return m, nil
	case "/":
		m.folderFilterOn = true
		m.folderFilter.Focus()
		return m, textinput.Blink
	case "up", "k":
		if m.folderCursor > 0 {
			m.folderCursor--
		}
		m.syncFolderScroll()
	case "down", "j":
		if m.folderCursor < m.folderItemCount()-1 {
			m.folderCursor++
		}
		m.syncFolderScroll()
	case "pgup", "ctrl+u":
		step := max(5, m.folderVisibleRows()/2)
		m.folderCursor = max(0, m.folderCursor-step)
		m.syncFolderScroll()
	case "pgdown", "ctrl+d":
		step := max(5, m.folderVisibleRows()/2)
		if total := m.folderItemCount(); total > 0 {
			m.folderCursor = min(total-1, m.folderCursor+step)
		}
		m.syncFolderScroll()
	case "h":
		m.showHidden = !m.showHidden
		return m, m.loadFoldersCmd(m.folderListing.Path)
	case "r":
		return m, m.loadFoldersCmd(m.folderListing.Path)
	case "g":
		m.pathInputMode = true
		m.pathInput.SetValue(m.folderListing.Path)
		m.pathInput.Focus()
		return m, textinput.Blink
	case "s":
		m.prevScreen = screenFolders
		m.serverNames = m.cfg.ServerNames()
		m.screen = screenServers
		return m, nil
	case " ", "o":
		if m.folderListing.Path != "" {
			return m.openFolder(m.folderListing.Path)
		}
	case "enter":
		return m.activateSelectedFolder()
	}
	return m, nil
}

func (m *Model) activateSelectedFolder() (tea.Model, tea.Cmd) {
	recents := m.filteredRecentFolders()
	browse := m.filteredBrowseFolders()
	idx := m.folderCursor
	if idx < len(recents) {
		return m.openFolder(recents[idx].Path)
	}
	idx -= len(recents)
	if m.folderListing.Parent != "" && strings.TrimSpace(m.folderFilter.Value()) == "" {
		if idx == 0 {
			m.folderCursor = len(recents)
			m.folderScroll = 0
			return m, m.loadFoldersCmd(m.folderListing.Parent)
		}
		idx--
	}
	if idx >= 0 && idx < len(browse) {
		target := browse[idx].Path
		m.folderFilter.SetValue("")
		m.folderCursor = len(m.recentFolders)
		m.folderScroll = 0
		return m, m.loadFoldersCmd(target)
	}
	return m, nil
}

func (m *Model) openFolder(dir string) (tea.Model, tea.Cmd) {
	m.currentDir = dir
	m.state.RecordFolder(m.profile.Name, dir)
	_ = m.opts.Store.SaveState(m.state)
	m.sessionCursor = 0
	m.sessionScroll = 0
	m.filterInput.SetValue("")
	m.folderFilter.SetValue("")
	m.rebuildFilteredSessions()
	m.screen = screenSessions
	return m, m.loadSessionsCmd()
}

func (m *Model) updateSessions(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.filterMode {
		switch msg.String() {
		case "esc":
			m.filterMode = false
			m.filterInput.Blur()
			return m, nil
		case "up":
			if m.sessionCursor > 0 {
				m.sessionCursor--
			}
			m.syncSessionScroll()
			return m, nil
		case "down":
			if m.sessionCursor < len(m.filteredSess) {
				m.sessionCursor++
			}
			m.syncSessionScroll()
			return m, nil
		case "pgup":
			step := max(5, m.sessionVisibleRows()/2)
			m.sessionCursor = max(0, m.sessionCursor-step)
			m.syncSessionScroll()
			return m, nil
		case "pgdown":
			step := max(5, m.sessionVisibleRows()/2)
			m.sessionCursor = min(len(m.filteredSess), m.sessionCursor+step)
			m.syncSessionScroll()
			return m, nil
		case "enter":
			m.filterMode = false
			m.filterInput.Blur()
			if m.sessionCursor > 0 && m.sessionCursor-1 < len(m.filteredSess) {
				m.attachingSess = true
				m.notice = "Loading session…"
				m.errMsg = ""
				return m, tea.Batch(m.attachSessionCmd(m.filteredSess[m.sessionCursor-1].ID), m.spinner.Tick)
			}
			return m, nil
		}
		var cmd tea.Cmd
		m.filterInput, cmd = m.filterInput.Update(msg)
		m.rebuildFilteredSessions()
		if len(m.filteredSess) > 0 && m.sessionCursor == 0 {
			m.sessionCursor = 1
		}
		m.syncSessionScroll()
		return m, cmd
	}

	switch msg.String() {
	case "esc":
		m.screen = screenFolders
		return m, m.loadFoldersCmd(m.currentDir)
	case "s":
		m.prevScreen = screenSessions
		m.serverNames = m.cfg.ServerNames()
		m.screen = screenServers
		return m, nil
	case "up", "k":
		if m.sessionCursor > 0 {
			m.sessionCursor--
		}
		m.syncSessionScroll()
	case "down", "j":
		if m.sessionCursor < len(m.filteredSess) {
			m.sessionCursor++
		}
		m.syncSessionScroll()
	case "pgup", "ctrl+u":
		step := max(5, m.sessionVisibleRows()/2)
		m.sessionCursor = max(0, m.sessionCursor-step)
		m.syncSessionScroll()
	case "pgdown", "ctrl+d":
		step := max(5, m.sessionVisibleRows()/2)
		m.sessionCursor = min(len(m.filteredSess), m.sessionCursor+step)
		m.syncSessionScroll()
	case "/":
		m.filterMode = true
		m.filterInput.Focus()
		return m, textinput.Blink
	case "a":
		m.includeArchived = !m.includeArchived
		m.rebuildFilteredSessions()
	case "r":
		return m, m.loadSessionsCmd()
	case "n":
		return m, m.openNewSessionModal()
	case "enter":
		if m.sessionCursor == 0 {
			return m, m.openNewSessionModal()
		}
		idx := m.sessionCursor - 1
		if idx >= 0 && idx < len(m.filteredSess) {
			m.attachingSess = true
			m.notice = "Loading session…"
			m.errMsg = ""
			return m, tea.Batch(m.attachSessionCmd(m.filteredSess[idx].ID), m.spinner.Tick)
		}
	}
	return m, nil
}

func (m *Model) updateChat(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Active permission/question/elicitation request takes priority.
	if m.reqPanel.active {
		ans, done, cmd := m.reqPanel.Update(msg)
		if done && m.backend != nil && m.transcript != nil {
			sessID := m.transcript.Session.ID
			reqID := m.reqPanel.req.ID
			b := m.backend
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				err := b.RespondRequest(ctx, sessID, reqID, ans)
				return actionResultMsg{err: err}
			}
		}
		return m, cmd
	}

	// Single tool-block focus navigation (Ctrl+T).
	if m.blockFocusMode {
		ids := CollapsibleIDs(m.transcript)
		switch msg.String() {
		case "esc", "ctrl+t":
			m.blockFocusMode = false
			m.focusedBlockID = ""
			m.composer.Focus()
			m.refreshViewport()
			return m, nil
		case "up", "k", "p":
			if m.focusedBlockIdx > 0 {
				m.focusedBlockIdx--
				m.focusedBlockID = ids[m.focusedBlockIdx]
				m.refreshViewport()
			}
			return m, nil
		case "down", "j", "n":
			if m.focusedBlockIdx < len(ids)-1 {
				m.focusedBlockIdx++
				m.focusedBlockID = ids[m.focusedBlockIdx]
				m.refreshViewport()
			}
			return m, nil
		case "enter", " ":
			if m.transcript != nil && m.focusedBlockID != "" {
				m.transcript.ToggleExpanded(m.focusedBlockID)
				m.refreshViewport()
			}
			return m, nil
		}
		return m, nil
	}

	// Autocomplete popup navigation
	if m.compActive {
		switch msg.String() {
		case "esc":
			m.compActive = false
			m.syncChatLayout()
			return m, nil
		case "up":
			if m.compCursor > 0 {
				m.compCursor--
			}
			return m, nil
		case "down":
			if m.compCursor < len(m.compItems)-1 {
				m.compCursor++
			}
			return m, nil
		case "tab", "enter":
			if len(m.compItems) > 0 {
				m.applyCompletion(m.compItems[m.compCursor].value)
			}
			m.compActive = false
			m.syncChatLayout()
			return m, nil
		}
	}

	switch msg.String() {
	case "ctrl+b":
		m.sidebarOpen = !m.sidebarOpen
		m.syncChatLayout()
		m.refreshViewport()
		return m, nil
	case "ctrl+g":
		m.openDiffModal()
		return m, nil
	case "ctrl+t":
		m.enterBlockFocus()
		return m, nil
	case "ctrl+o":
		if m.transcript != nil {
			m.transcript.SetAllExpanded(!m.transcript.ExpandAll)
			m.refreshViewport()
		}
		return m, nil
	case "pgup", "ctrl+u":
		m.followTail = false
		m.viewport.HalfPageUp()
		return m, m.maybeLoadOlderHistory()
	case "pgdown", "ctrl+d":
		m.viewport.HalfPageDown()
		if m.viewport.AtBottom() {
			m.followTail = true
			m.unseenNew = false
		}
		return m, nil
	case "esc":
		if m.transcript != nil && m.transcript.Session.Status == domain.StatusRunning && m.backend != nil {
			id := m.transcript.Session.ID
			b := m.backend
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				return actionResultMsg{notice: "Interrupt sent", err: b.Interrupt(ctx, id)}
			}
		}
		return m, nil
	case "up":
		if len(m.promptHistory) > 0 && (m.composer.Value() == "" || m.historyIdx >= 0) && m.composer.Line() == 0 {
			if m.historyIdx == -1 {
				m.historyDraft = m.composer.Value()
				m.historyIdx = len(m.promptHistory) - 1
			} else if m.historyIdx > 0 {
				m.historyIdx--
			}
			m.composer.SetValue(m.promptHistory[m.historyIdx])
			m.syncChatLayout()
			return m, nil
		}
	case "down":
		if m.historyIdx >= 0 && m.composer.Line() >= m.composer.LineCount()-1 {
			if m.historyIdx < len(m.promptHistory)-1 {
				m.historyIdx++
				m.composer.SetValue(m.promptHistory[m.historyIdx])
			} else {
				m.historyIdx = -1
				m.composer.SetValue(m.historyDraft)
			}
			m.syncChatLayout()
			return m, nil
		}
	case "alt+enter", "ctrl+j":
		m.composer.InsertString("\n")
		m.syncChatLayout()
		return m, nil
	case "enter":
		return m.submitComposer()
	}

	var cmd tea.Cmd
	m.composer, cmd = m.composer.Update(msg)
	m.syncChatLayout()
	compCmd := m.updateAutocomplete()
	return m, tea.Batch(cmd, compCmd)
}

func (m *Model) maybeLoadOlderHistory() tea.Cmd {
	if m.loadingHistory || m.transcript == nil || !m.transcript.HasMoreHistory || m.backend == nil {
		return nil
	}
	if m.viewport.YOffset > 2 {
		return nil
	}
	return m.loadOlderHistoryCmd()
}

func (m *Model) autoFillHistoryCmd() tea.Cmd {
	if m.loadingHistory || m.transcript == nil || !m.transcript.HasMoreHistory || m.backend == nil {
		return nil
	}
	if m.autoHistoryLoads >= maxAutoHistoryLoads || m.viewport.TotalLineCount() >= m.viewport.Height {
		return nil
	}
	m.autoHistoryLoads++
	return m.loadOlderHistoryCmd()
}

func (m *Model) loadOlderHistoryCmd() tea.Cmd {
	m.loadingHistory = true
	id := m.transcript.Session.ID
	before := m.transcript.OldestSeq
	b := m.backend
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), remoteCallTimeout)
		defer cancel()
		page, err := b.SessionEventsPage(ctx, id, before, 100)
		return historyPrependedMsg{page: page, err: err}
	}
}

func (m *Model) openSessionSwitcher() (tea.Model, tea.Cmd) {
	if m.backend != nil {
		m.backend.SetSubscribedSession("")
	}
	m.transcript = nil
	m.blockFocusMode = false
	m.focusedBlockID = ""
	m.screen = screenSessions
	return m, m.loadSessionsCmd()
}

func (m *Model) submitComposer() (tea.Model, tea.Cmd) {
	raw := strings.TrimSpace(m.composer.Value())
	if raw == "" {
		return m, nil
	}
	m.composer.Reset()
	m.historyIdx = -1
	m.historyDraft = ""
	m.compActive = false
	m.syncChatLayout()

	if sc := remoteclient.ParseSlashCommand(raw); sc.Kind != remoteclient.CmdNone {
		return m.execSlashCommand(sc)
	}
	if len(m.promptHistory) == 0 || m.promptHistory[len(m.promptHistory)-1] != raw {
		m.promptHistory = append(m.promptHistory, raw)
		if len(m.promptHistory) > 100 {
			m.promptHistory = m.promptHistory[len(m.promptHistory)-100:]
		}
	}
	if m.backend == nil || m.transcript == nil {
		return m, nil
	}
	id := m.transcript.Session.ID
	isRunning := m.transcript.Session.Status == domain.StatusRunning
	b := m.backend
	m.followTail = true
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var err error
		if isRunning {
			err = b.Steer(ctx, id, raw)
		} else {
			err = b.SendMessage(ctx, id, raw)
		}
		return actionResultMsg{err: err}
	}
}

func (m *Model) execSlashCommand(sc remoteclient.SlashCommand) (tea.Model, tea.Cmd) {
	switch sc.Kind {
	case remoteclient.CmdQuit:
		m.Close()
		return m, tea.Quit
	case remoteclient.CmdPalette:
		return m, m.openCommandPalette()
	case remoteclient.CmdDiff:
		m.openDiffModal()
		return m, nil
	case remoteclient.CmdSidebar:
		m.sidebarOpen = !m.sidebarOpen
		m.syncChatLayout()
		m.refreshViewport()
		return m, nil
	case remoteclient.CmdMouse:
		return m.toggleMouse()
	case remoteclient.CmdServer:
		if sc.Args != "" {
			if p, err := m.cfg.GetServer(sc.Args); err == nil {
				m.transcript = nil
				m.screen = screenConnecting
				m.connectStart = time.Now()
				m.connectingMsg = fmt.Sprintf("Connecting to %s…", p.Name)
				return m, tea.Batch(m.connectCmd(p), m.spinner.Tick)
			}
			m.errMsg = fmt.Sprintf("Unknown server %q", sc.Args)
			return m, nil
		}
		m.prevScreen = screenChat
		m.serverNames = m.cfg.ServerNames()
		m.screen = screenServers
		return m, nil
	case remoteclient.CmdFolder:
		m.screen = screenFolders
		return m, m.loadFoldersCmd(sc.Args)
	case remoteclient.CmdSession:
		return m.openSessionSwitcher()
	case remoteclient.CmdNew:
		return m, m.openNewSessionModal()
	case remoteclient.CmdFork:
		if m.backend == nil || m.transcript == nil {
			return m, nil
		}
		id := m.transcript.Session.ID
		b := m.backend
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), remoteCallTimeout)
			defer cancel()
			forked, err := b.Fork(ctx, id)
			if err != nil {
				return actionResultMsg{err: err}
			}
			page, _ := b.SessionEventsPage(ctx, forked.ID, 0, 100)
			return sessionAttachedMsg{session: forked, page: page}
		}
	case remoteclient.CmdModel:
		if m.transcript == nil {
			return m, nil
		}
		m.modal = modalModel
		m.modelCursor = 0
		m.modelScroll = 0
		m.effortIdx = 0
		return m, m.loadModelsCmd(m.transcript.Session.Agent, m.transcript.Session.Cwd)
	case remoteclient.CmdMode:
		if m.transcript == nil {
			return m, nil
		}
		m.modal = modalMode
		m.modeOpts = permissionModesFor(m.transcript.Session.Agent)
		m.modeCursor = 0
		return m, nil
	case remoteclient.CmdTransport:
		if sc.Args != "" {
			mode := remoteclient.TransportMode(strings.ToLower(sc.Args))
			if mode.Valid() && m.backend != nil {
				b := m.backend
				return m, func() tea.Msg {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					err := b.SetTransportMode(ctx, mode)
					return actionResultMsg{notice: "Transport switched to " + string(mode), err: err}
				}
			}
		}
		m.modal = modalTransport
		return m, nil
	case remoteclient.CmdReconnect:
		if m.backend == nil {
			return m, nil
		}
		b := m.backend
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			return actionResultMsg{notice: "Reconnected", err: b.Reconnect(ctx)}
		}
	case remoteclient.CmdExpand:
		if m.transcript != nil {
			m.transcript.SetAllExpanded(true)
			m.refreshViewport()
		}
		return m, nil
	case remoteclient.CmdCollapse:
		if m.transcript != nil {
			m.transcript.SetAllExpanded(false)
			m.refreshViewport()
		}
		return m, nil
	case remoteclient.CmdCopy:
		return m, m.copyLastAssistant()
	case remoteclient.CmdHelp:
		m.modal = modalHelp
		return m, nil
	}
	return m, nil
}

func (m *Model) updateAutocomplete() tea.Cmd {
	val := m.composer.Value()
	if strings.HasPrefix(val, "/") && !strings.Contains(val, " ") && !strings.Contains(val, "\n") {
		q := strings.ToLower(val[1:])
		var items []completionItem
		for _, lc := range remoteclient.LocalSlashCommands {
			if strings.Contains(lc.Name, q) {
				items = append(items, completionItem{label: "/" + lc.Name, desc: lc.Description, value: "/" + lc.Name})
			}
		}
		for _, rc := range m.remoteCmds {
			if strings.Contains(strings.ToLower(rc.Name), q) {
				items = append(items, completionItem{label: "/" + rc.Name, desc: rc.Description, value: "/" + rc.Name})
			}
		}
		if len(items) > 8 {
			items = items[:8]
		}
		m.compActive = len(items) > 0
		m.compKind = "/"
		m.compItems = items
		m.compCursor = 0
		m.syncChatLayout()
		return nil
	}

	fields := strings.Fields(val)
	if len(fields) > 0 && strings.HasPrefix(fields[len(fields)-1], "@") && !strings.HasSuffix(val, " ") && m.backend != nil && m.transcript != nil {
		q := strings.TrimPrefix(fields[len(fields)-1], "@")
		m.compActive = true
		m.compKind = "@"
		id := m.transcript.Session.ID
		b := m.backend
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			files, _ := b.CompleteFiles(ctx, id, q)
			if len(files) > 8 {
				files = files[:8]
			}
			return filesCompletedMsg{query: q, files: files}
		}
	}
	if m.compActive {
		m.compActive = false
		m.syncChatLayout()
	}
	return nil
}

func (m *Model) applyCompletion(replacement string) {
	val := m.composer.Value()
	if m.compKind == "/" {
		m.composer.SetValue(replacement + " ")
		return
	}
	if idx := strings.LastIndex(val, "@"); idx >= 0 {
		m.composer.SetValue(val[:idx] + replacement + " ")
	}
}

// --- Modal Update Handlers ---

func (m *Model) updateModal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.modal == modalPalette {
		return m.updatePaletteModal(msg)
	}
	if m.modal == modalDiff {
		return m.updateDiffModal(msg)
	}
	if msg.String() == "esc" {
		m.modal = modalNone
		return m, nil
	}
	switch m.modal {
	case modalNewSession:
		switch msg.String() {
		case "tab", "down", "j":
			m.modalField = (m.modalField + 1) % 4
		case "shift+tab", "up", "k":
			m.modalField = (m.modalField + 3) % 4
		case "left", "h":
			return m, m.stepNewSessionField(-1)
		case "right", "l":
			return m, m.stepNewSessionField(1)
		case "enter":
			agent := m.newAgents[m.newAgentIdx]
			modelID := ""
			if m.modelCursor > 0 && m.modelCursor-1 < len(m.modelList) {
				modelID = m.modelList[m.modelCursor-1].ID
			}
			effort := m.effortOpts[m.effortIdx]
			mode := ""
			if m.modeCursor < len(m.modeOpts) {
				mode = m.modeOpts[m.modeCursor]
			}
			m.modal = modalNone
			b := m.backend
			cwd := m.currentDir
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), remoteCallTimeout)
				defer cancel()
				sess, err := b.CreateSession(ctx, remoteclient.CreateSessionParams{
					Agent: agent, Cwd: cwd, Model: modelID, Effort: effort, PermissionMode: mode,
				})
				if err != nil {
					return actionResultMsg{err: err}
				}
				cmds, _ := b.ListCommands(ctx, sess.ID)
				return sessionAttachedMsg{session: sess, commands: cmds}
			}
		}
	case modalModel:
		switch msg.String() {
		case "up", "k":
			if m.modelCursor > 0 {
				m.modelCursor--
			}
			m.modelScroll = adjustScroll(m.modelScroll, m.modelCursor, max(4, m.height-12), len(m.modelList)+1)
		case "down", "j":
			if m.modelCursor < len(m.modelList) {
				m.modelCursor++
			}
			m.modelScroll = adjustScroll(m.modelScroll, m.modelCursor, max(4, m.height-12), len(m.modelList)+1)
		case "left", "h":
			m.effortIdx = (m.effortIdx + len(m.effortOpts) - 1) % len(m.effortOpts)
		case "right", "l":
			m.effortIdx = (m.effortIdx + 1) % len(m.effortOpts)
		case "enter":
			modelID := ""
			if m.modelCursor > 0 && m.modelCursor-1 < len(m.modelList) {
				modelID = m.modelList[m.modelCursor-1].ID
			}
			effort := m.effortOpts[m.effortIdx]
			m.modal = modalNone
			id := m.transcript.Session.ID
			b := m.backend
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				s, err := b.SetModel(ctx, id, modelID, effort)
				return actionResultMsg{notice: "Updated model", sess: &s, err: err}
			}
		}
	case modalMode:
		switch msg.String() {
		case "up", "k":
			if m.modeCursor > 0 {
				m.modeCursor--
			}
		case "down", "j":
			if m.modeCursor < len(m.modeOpts)-1 {
				m.modeCursor++
			}
		case "enter":
			mode := m.modeOpts[m.modeCursor]
			m.modal = modalNone
			id := m.transcript.Session.ID
			b := m.backend
			return m, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				s, err := b.SetPermissionMode(ctx, id, mode)
				return actionResultMsg{notice: "Permission mode updated", sess: &s, err: err}
			}
		}
	case modalTransport:
		if m.backend == nil {
			m.modal = modalNone
			return m, nil
		}
		b := m.backend
		switch msg.String() {
		case "1":
			m.modal = modalNone
			return m, func() tea.Msg {
				return actionResultMsg{notice: "Transport: auto", err: b.SetTransportMode(context.Background(), remoteclient.TransportAuto)}
			}
		case "2":
			m.modal = modalNone
			return m, func() tea.Msg {
				return actionResultMsg{notice: "Transport: webrtc", err: b.SetTransportMode(context.Background(), remoteclient.TransportWebRTC)}
			}
		case "3":
			m.modal = modalNone
			return m, func() tea.Msg {
				return actionResultMsg{notice: "Transport: http", err: b.SetTransportMode(context.Background(), remoteclient.TransportHTTP)}
			}
		case "r":
			m.modal = modalNone
			return m, func() tea.Msg {
				return actionResultMsg{notice: "Reconnected", err: b.Reconnect(context.Background())}
			}
		}
	case modalHelp:
		m.modal = modalNone
	}
	return m, nil
}

func (m *Model) stepNewSessionField(delta int) tea.Cmd {
	switch m.modalField {
	case 0:
		m.newAgentIdx = (m.newAgentIdx + delta + len(m.newAgents)) % len(m.newAgents)
		m.modelCursor = 0
		m.modelScroll = 0
		m.modeOpts = permissionModesFor(m.newAgents[m.newAgentIdx])
		m.modeCursor = 0
		return m.loadModelsCmd(m.newAgents[m.newAgentIdx], m.currentDir)
	case 1:
		total := len(m.modelList) + 1
		m.modelCursor = (m.modelCursor + delta + total) % total
	case 2:
		m.effortIdx = (m.effortIdx + delta + len(m.effortOpts)) % len(m.effortOpts)
	case 3:
		m.modeCursor = (m.modeCursor + delta + len(m.modeOpts)) % len(m.modeOpts)
	}
	return nil
}

// --- View Rendering ---

func (m *Model) View() string {
	if m.modal != modalNone {
		modal := m.viewModalOverlay()
		return lipgloss.Place(max(40, m.width), max(14, m.height), lipgloss.Center, lipgloss.Center, modal)
	}
	switch m.screen {
	case screenSetup:
		return lipgloss.Place(max(40, m.width), max(14, m.height), lipgloss.Center, lipgloss.Center, m.viewSetup())
	case screenServers:
		return lipgloss.Place(max(40, m.width), max(14, m.height), lipgloss.Center, lipgloss.Center, m.viewServers())
	case screenConnecting:
		return lipgloss.Place(max(40, m.width), max(14, m.height), lipgloss.Center, lipgloss.Center, m.viewConnecting())
	case screenFolders:
		return m.viewFolders()
	case screenSessions:
		return m.viewSessions()
	case screenChat:
		return m.viewChat()
	}
	return ""
}

func (m *Model) viewHeader(sub, right string) string {
	badge := FormatTransportBadge(m.transportStat, m.styles)
	leftTop := fmt.Sprintf("● %s", m.profile.Name)
	if m.currentDir != "" {
		leftTop += "  │  " + remoteclient.ShortenPath(m.currentDir, m.remoteHome)
	}
	innerW := max(20, m.width-2)
	top := joinLeftRight(m.styles.bold.Render(leftTop), badge, innerW)
	bottom := joinLeftRight(m.styles.headerSub.Render(truncateVisual(sub, max(16, innerW-lipgloss.Width(right)-2))), right, innerW)
	return m.styles.headerBar.Width(max(20, m.width)).Render(top + "\n" + bottom)
}

func joinLeftRight(left, right string, width int) string {
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	if right == "" {
		return left
	}
	gap := width - lw - rw
	if gap < 2 {
		gap = 2
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) viewSetup() string {
	var b strings.Builder
	b.WriteString(m.styles.title.Render("Chamber — Add Remote Server") + "\n\n")
	labels := []string{"Name", "Server URL", "Token or Token File", "Transport", "Signaling URL (optional)"}
	for i, lbl := range labels {
		prefix := "  "
		if i == m.setupFocus {
			prefix = "▸ "
		}
		b.WriteString(prefix + m.styles.accent.Render(lbl) + "\n")
		b.WriteString("  " + m.setupInputs[i].View() + "\n\n")
	}
	if m.setupErr != "" {
		b.WriteString(m.styles.errText.Render("Error: "+m.setupErr) + "\n\n")
	}
	b.WriteString(m.styles.muted.Render("Tab/↑/↓ move · Enter next/save · Esc cancel · Ctrl+Q quit"))
	return m.styles.modalBox.Width(min(max(44, m.width-4), 76)).Render(b.String())
}

func (m *Model) viewServers() string {
	boxW := min(max(50, m.width-6), 82)
	innerW := boxW - 6
	var b strings.Builder
	b.WriteString(m.styles.title.Render("Remote Servers") + "\n\n")
	if len(m.serverNames) == 0 {
		b.WriteString(m.styles.muted.Render("No servers configured. Press 'a' to add one.") + "\n")
	}
	for i, name := range m.serverNames {
		p := m.cfg.Servers[name]
		cursor := "  "
		if i == m.serverCursor {
			cursor = "▸ "
		}
		star := " "
		if name == m.cfg.DefaultServer {
			star = "★"
		}
		target := p.URL
		if target == "" {
			target = "rendezvous:" + p.SignalingURL
		}
		line := fmt.Sprintf("%s%s %s  %s  %s", cursor, star, padRight(name, 16), padRight(string(p.EffectiveTransport()), 7), truncateVisual(target, max(12, innerW-30)))
		if i == m.serverCursor {
			b.WriteString(m.styles.selectedRow.Width(innerW).Render(line) + "\n")
		} else {
			b.WriteString(line + "\n")
		}
	}
	if m.errMsg != "" {
		b.WriteString("\n" + m.styles.errText.Render("Error: "+m.errMsg) + "\n")
	}
	b.WriteString("\n" + m.styles.muted.Render("Enter connect · a add · d delete · Esc back · Ctrl+Q quit"))
	return m.styles.modalBox.Width(boxW).Render(b.String())
}

func (m *Model) viewConnecting() string {
	elapsed := ""
	if !m.connectStart.IsZero() && time.Since(m.connectStart) >= time.Second {
		elapsed = fmt.Sprintf(" (%s)", time.Since(m.connectStart).Truncate(time.Second))
	}
	var b strings.Builder
	b.WriteString(m.styles.title.Render("Chamber") + "\n\n")
	b.WriteString(m.styles.badgeLive.Render(m.spinner.View()+" "+m.connectingMsg+elapsed) + "\n\n")
	b.WriteString(m.styles.muted.Render("Esc switch server · Ctrl+Q quit"))
	return m.styles.modalBox.Width(min(max(44, m.width-8), 64)).Render(b.String())
}

func (m *Model) folderVisibleRows() int {
	overhead := 10
	if m.pathInputMode || m.folderFilterOn || m.folderFilter.Value() != "" {
		overhead += 2
	}
	if m.errMsg != "" {
		overhead += 2
	}
	return max(3, m.height-overhead)
}

func (m *Model) sessionVisibleRows() int {
	overhead := 11
	if m.filterMode || m.filterInput.Value() != "" {
		overhead += 2
	}
	if m.errMsg != "" || m.notice != "" {
		overhead += 2
	}
	return max(3, m.height-overhead)
}

func (m *Model) syncSessionScroll() {
	if m.sessionCursor == 0 {
		m.sessionScroll = 0
		return
	}
	m.sessionScroll = adjustScroll(m.sessionScroll, m.sessionCursor-1, m.sessionVisibleRows(), len(m.filteredSess))
}

func (m *Model) syncFolderScroll() {
	recents := m.filteredRecentFolders()
	var cursorRow int
	totalRows := m.folderItemCount() + 1
	if len(recents) > 0 {
		totalRows += 2
		if m.folderCursor < len(recents) {
			cursorRow = 1 + m.folderCursor
		} else {
			cursorRow = 3 + m.folderCursor
		}
	} else {
		cursorRow = 1 + m.folderCursor
	}
	m.folderScroll = adjustScroll(m.folderScroll, cursorRow, m.folderVisibleRows(), totalRows)
}

func (m *Model) viewFolders() string {
	var b strings.Builder
	b.WriteString(m.viewHeader("Select a remote directory", m.styles.muted.Render("Ctrl+P palette")) + "\n\n")
	if m.pathInputMode {
		b.WriteString("  Go to path: " + m.pathInput.View() + "\n\n")
	} else if m.folderFilterOn || m.folderFilter.Value() != "" {
		b.WriteString("  Filter: " + m.folderFilter.View() + "\n\n")
	}

	recents := m.filteredRecentFolders()
	browse := m.filteredBrowseFolders()
	rowW := max(40, m.width-2)
	pathCol := min(46, max(22, rowW-32))

	var rows []string
	cursorRow := 0
	idx := 0
	if len(recents) > 0 {
		rows = append(rows, m.styles.sectionHdr.Render("  Recent & Active Directories"))
		for _, rf := range recents {
			cursor := "  "
			if idx == m.folderCursor {
				cursor = "▸ "
				cursorRow = len(rows)
			}
			meta := fmt.Sprintf("%d sessions", rf.SessionCount)
			if rf.RunningCount > 0 {
				meta += fmt.Sprintf(" · %d running", rf.RunningCount)
			}
			if rf.PendingRequests > 0 {
				meta += fmt.Sprintf(" · ⚠ %d waiting", rf.PendingRequests)
			}
			line := fmt.Sprintf("%s%s  %s", cursor, padRight(remoteclient.ShortenPath(rf.Path, m.remoteHome), pathCol), meta)
			if idx == m.folderCursor {
				rows = append(rows, m.styles.selectedRow.Width(rowW).Render(line))
			} else {
				rows = append(rows, line)
			}
			idx++
		}
		rows = append(rows, "")
	}
	rows = append(rows, m.styles.sectionHdr.Render("  Browse: "+remoteclient.ShortenPath(m.folderListing.Path, m.remoteHome)))
	if m.folderListing.Parent != "" && strings.TrimSpace(m.folderFilter.Value()) == "" {
		cursor := "  "
		if idx == m.folderCursor {
			cursor = "▸ "
			cursorRow = len(rows)
		}
		line := cursor + ".."
		if idx == m.folderCursor {
			rows = append(rows, m.styles.selectedRow.Width(rowW).Render(line))
		} else {
			rows = append(rows, line)
		}
		idx++
	}
	for _, f := range browse {
		cursor := "  "
		if idx == m.folderCursor {
			cursor = "▸ "
			cursorRow = len(rows)
		}
		tag := ""
		if f.Repo {
			tag = " [git]"
		}
		line := cursor + f.Name + "/" + tag
		if idx == m.folderCursor {
			rows = append(rows, m.styles.selectedRow.Width(rowW).Render(line))
		} else {
			rows = append(rows, line)
		}
		idx++
	}

	visible := m.folderVisibleRows()
	start := adjustScroll(m.folderScroll, cursorRow, visible, len(rows))
	end := min(len(rows), start+visible)
	if start > 0 {
		b.WriteString(m.styles.muted.Render(fmt.Sprintf("  ▲ %d lines above", start)) + "\n")
	}
	for _, row := range rows[start:end] {
		b.WriteString(row + "\n")
	}
	if end < len(rows) {
		b.WriteString(m.styles.muted.Render(fmt.Sprintf("  ▼ %d more lines (PgDn / wheel)", len(rows)-end)) + "\n")
	}
	if m.errMsg != "" {
		b.WriteString("\n" + m.styles.errText.Render("  Error: "+m.errMsg) + "\n")
	}
	b.WriteString("\n" + m.styles.footerBar.Width(max(20, m.width)).Render("Enter open/descend · Space/o open current dir · / filter · g path · h hidden · s server"))
	return b.String()
}

func (m *Model) viewSessions() string {
	var b strings.Builder
	sub := fmt.Sprintf("Choose a session (%d) or create a new one", len(m.filteredSess))
	b.WriteString(m.viewHeader(sub, m.styles.muted.Render("Ctrl+P palette")) + "\n\n")
	if m.filterMode || m.filterInput.Value() != "" {
		b.WriteString("  Filter: " + m.filterInput.View() + "\n\n")
	}

	rowW := max(40, m.width-2)
	titleCol := min(44, max(20, rowW-36))

	newCursor := "  "
	if m.sessionCursor == 0 {
		newCursor = "▸ "
	}
	newLine := newCursor + "+ New session in " + remoteclient.ShortenPath(m.currentDir, m.remoteHome)
	if m.sessionCursor == 0 {
		b.WriteString(m.styles.selectedRow.Width(rowW).Render(newLine) + "\n\n")
	} else {
		b.WriteString(m.styles.accent.Render(newLine) + "\n\n")
	}
	if len(m.filteredSess) == 0 {
		b.WriteString(m.styles.muted.Render("  No existing sessions in this directory yet.") + "\n")
	} else {
		visible := m.sessionVisibleRows()
		selIdx := max(0, m.sessionCursor-1)
		start := adjustScroll(m.sessionScroll, selIdx, visible, len(m.filteredSess))
		end := min(len(m.filteredSess), start+visible)
		if start > 0 {
			b.WriteString(m.styles.muted.Render(fmt.Sprintf("  ▲ %d newer sessions above (PgUp / wheel)", start)) + "\n")
		}
		now := time.Now()
		for i := start; i < end; i++ {
			s := m.filteredSess[i]
			cursor := "  "
			if m.sessionCursor == i+1 {
				cursor = "▸ "
			}
			title := s.Title
			if title == "" {
				title = string(s.ID)
			}
			if s.Pinned {
				title = "★ " + title
			}
			age := FormatRelativeTime(s.ActiveAt, now)
			if age == "" {
				age = FormatRelativeTime(s.CreatedAt, now)
			}
			line := fmt.Sprintf("%s%s  [%s]  %s  %s",
				cursor,
				padRight(title, titleCol),
				padRight(string(s.Agent), 8),
				padRight(string(s.Status), 11),
				age,
			)
			if m.sessionCursor == i+1 {
				b.WriteString(m.styles.selectedRow.Width(rowW).Render(line) + "\n")
			} else {
				b.WriteString(line + "\n")
			}
		}
		if end < len(m.filteredSess) {
			b.WriteString(m.styles.muted.Render(fmt.Sprintf("  ▼ %d more sessions below (PgDn / wheel / / filter)", len(m.filteredSess)-end)) + "\n")
		}
	}
	if m.errMsg != "" {
		b.WriteString("\n" + m.styles.errText.Render("  Error: "+m.errMsg) + "\n")
	} else if m.attachingSess || m.notice != "" {
		prefix := ""
		if m.attachingSess {
			prefix = m.spinner.View() + " "
		}
		b.WriteString("\n  " + m.styles.toastPill.Render(prefix+m.notice) + "\n")
	}
	b.WriteString("\n" + m.styles.footerBar.Width(max(20, m.width)).Render("Enter open · n new · / filter · PgUp/PgDn or wheel · a archived · Esc folders · s server"))
	return b.String()
}

func (m *Model) viewChat() string {
	sub := ""
	rightHdr := ""
	if m.transcript != nil {
		s := m.transcript.Session
		title := s.Title
		if title == "" {
			title = string(s.ID)
		}
		model := s.Model
		if model == "" {
			model = "default"
		}
		mode := s.PermissionMode
		if mode == "" {
			mode = "default"
		}
		sub = fmt.Sprintf("%s · %s · %s · mode:%s · %s", truncateVisual(title, 36), s.Agent, model, mode, s.Status)
		if q, ok := m.transcript.Quotas[s.Agent]; ok && len(q.Windows) > 0 {
			rightHdr = m.styles.muted.Render(fmt.Sprintf("Quota: %d%%", int(q.Windows[0].UsedPct)))
		}
	}
	header := m.viewHeader(sub, rightHdr)

	paneW := m.chatPaneWidth()
	var left strings.Builder
	left.WriteString(m.viewport.View() + "\n")
	if m.unseenNew {
		left.WriteString(m.styles.badgeWarn.Render("  ↓ New messages (PgDn or wheel down to follow)") + "\n")
	}
	if m.reqPanel.active {
		left.WriteString(m.reqPanel.View(paneW, m.styles) + "\n")
	}
	if m.compActive && len(m.compItems) > 0 {
		var pb strings.Builder
		popW := min(max(36, paneW-4), 72)
		for i, item := range m.compItems {
			cur := "  "
			if i == m.compCursor {
				cur = "▸ "
			}
			line := cur + item.label
			if item.desc != "" {
				line += "  " + m.styles.muted.Render(item.desc)
			}
			if i == m.compCursor {
				pb.WriteString(m.styles.selectedRow.Width(popW-4).Render(cur+item.label+"  "+item.desc) + "\n")
			} else {
				pb.WriteString(line + "\n")
			}
		}
		left.WriteString(m.styles.popupBox.Width(popW).Render(strings.TrimRight(pb.String(), "\n")) + "\n")
	}

	cBox := m.styles.composerBox
	hint := "Enter send · ↑/↓ history · Ctrl+P palette · Ctrl+O expand · Ctrl+T focus tool · Ctrl+B sidebar"
	if m.blockFocusMode {
		hint = "[TOOL FOCUS] ↑/↓ switch block · Enter expand/collapse · Esc back to composer"
	} else if m.transcript != nil && m.transcript.Session.Status == domain.StatusRunning {
		cBox = m.styles.composerSteer
		hint = "[RUNNING] Enter steer · Esc interrupt · Ctrl+P palette · Ctrl+O expand · Ctrl+B sidebar"
	}
	left.WriteString(cBox.Width(max(20, paneW-2)).Render(m.composer.View()) + "\n")

	if m.errMsg != "" {
		left.WriteString(m.styles.errText.Render("  Error: "+m.errMsg) + "\n")
	} else if m.notice != "" {
		left.WriteString("  " + m.styles.toastPill.Render(m.notice) + "\n")
	}

	mainBody := strings.TrimRight(left.String(), "\n")
	if m.showSidebar() {
		bodyH := max(6, m.height-4)
		leftPane := lipgloss.NewStyle().Width(paneW).Render(mainBody)
		sb := RenderSidebar(m.transcript, m.profile, m.transportStat, sidebarWidth, bodyH, m.styles)
		mainBody = lipgloss.JoinHorizontal(lipgloss.Top, leftPane, sb)
	}

	footer := m.styles.footerBar.Width(max(20, m.width)).Render(truncateVisual(hint, max(20, m.width-2)))
	return header + "\n" + mainBody + "\n" + footer
}

func (m *Model) viewModalOverlay() string {
	if m.modal == modalPalette {
		return m.viewPaletteModal()
	}
	if m.modal == modalDiff {
		return m.viewDiffModal()
	}
	var b strings.Builder
	switch m.modal {
	case modalNewSession:
		b.WriteString(m.styles.title.Render("New Session in "+remoteclient.ShortenPath(m.currentDir, m.remoteHome)) + "\n\n")
		modelLabel := "(agent default)"
		if m.modelCursor > 0 && m.modelCursor-1 < len(m.modelList) {
			modelLabel = m.modelList[m.modelCursor-1].ID
		}
		effortLabel := m.effortOpts[m.effortIdx]
		if effortLabel == "" {
			effortLabel = "(default)"
		}
		modeLabel := "(default)"
		if m.modeCursor < len(m.modeOpts) && m.modeOpts[m.modeCursor] != "" {
			modeLabel = m.modeOpts[m.modeCursor]
		}
		rows := []struct{ k, v string }{
			{"Agent", string(m.newAgents[m.newAgentIdx])},
			{"Model", modelLabel},
			{"Effort", effortLabel},
			{"Permission", modeLabel},
		}
		for i, r := range rows {
			cur := "  "
			if i == m.modalField {
				cur = "▸ "
			}
			line := fmt.Sprintf("%s%s  ◀ %s ▶", cur, padRight(r.k+":", 12), r.v)
			if i == m.modalField {
				b.WriteString(m.styles.selectedRow.Render(line) + "\n")
			} else {
				b.WriteString(line + "\n")
			}
		}
		b.WriteString("\n" + m.styles.muted.Render("↑/↓ field · ←/→ change · Enter create · Esc cancel"))
	case modalModel:
		b.WriteString(m.styles.title.Render("Model & Reasoning Effort") + "\n\n")
		effort := m.effortOpts[m.effortIdx]
		if effort == "" {
			effort = "(default)"
		}
		fmt.Fprintf(&b, "Effort (←/→): %s\n\n", m.styles.accent.Render(effort))
		opts := append([]string{"(agent default)"}, func() []string {
			out := make([]string, len(m.modelList))
			for i, mi := range m.modelList {
				out[i] = mi.ID
			}
			return out
		}()...)
		visible := max(4, m.height-12)
		start := adjustScroll(m.modelScroll, m.modelCursor, visible, len(opts))
		end := min(len(opts), start+visible)
		if start > 0 {
			b.WriteString(m.styles.muted.Render(fmt.Sprintf("  ▲ %d above", start)) + "\n")
		}
		for i := start; i < end; i++ {
			label := opts[i]
			cur := "  "
			if i == m.modelCursor {
				cur = "▸ "
			}
			if i == m.modelCursor {
				b.WriteString(m.styles.selectedRow.Render(cur+label) + "\n")
			} else {
				b.WriteString(cur + label + "\n")
			}
		}
		if end < len(opts) {
			b.WriteString(m.styles.muted.Render(fmt.Sprintf("  ▼ %d more", len(opts)-end)) + "\n")
		}
		b.WriteString("\n" + m.styles.muted.Render("↑/↓ model · ←/→ effort · Enter apply · Esc cancel"))
	case modalMode:
		b.WriteString(m.styles.title.Render("Permission Mode") + "\n\n")
		for i, mode := range m.modeOpts {
			label := mode
			if label == "" {
				label = "(agent default)"
			}
			cur := "  "
			if i == m.modeCursor {
				cur = "▸ "
			}
			if i == m.modeCursor {
				b.WriteString(m.styles.selectedRow.Render(cur+label) + "\n")
			} else {
				b.WriteString(cur + label + "\n")
			}
		}
		b.WriteString("\n" + m.styles.muted.Render("↑/↓ select · Enter apply · Esc cancel"))
	case modalTransport:
		st := m.transportStat
		b.WriteString(m.styles.title.Render("Transport & Connection Diagnostics") + "\n\n")
		fmt.Fprintf(&b, "Server:     %s\n", m.profile.Name)
		fmt.Fprintf(&b, "Mode:       %s\n", st.Mode)
		fmt.Fprintf(&b, "Active:     %s (connected=%v)\n", st.Active, st.Connected)
		fmt.Fprintf(&b, "Route:      %s (%s)\n", st.Route, st.Protocol)
		if st.SignalingUsed != "" {
			fmt.Fprintf(&b, "Signaling:  %s\n", st.SignalingUsed)
		}
		if st.RTT > 0 {
			fmt.Fprintf(&b, "RTT:        %s\n", st.RTT.Round(time.Millisecond))
		}
		if st.LastError != "" {
			b.WriteString(m.styles.errText.Render("Last error: "+st.LastError) + "\n")
		}
		b.WriteString("\n" + m.styles.accent.Render("[1] auto  [2] webrtc  [3] http  [r] reconnect  [Esc] close"))
	case modalHelp:
		b.WriteString(m.styles.title.Render("Chamber Keybindings & Slash Commands") + "\n\n")
		for _, c := range remoteclient.LocalSlashCommands {
			fmt.Fprintf(&b, "  /%s %s\n", padRight(c.Name, 12), c.Description)
		}
		b.WriteString("\n" + m.styles.muted.Render("Ctrl+P palette · Ctrl+B sidebar · Ctrl+G diff · Ctrl+T focus tool · Ctrl+O expand all · Alt+M mouse · Ctrl+Q quit"))
	}
	return m.styles.modalBox.Width(min(max(44, m.width-4), 76)).Render(b.String())
}

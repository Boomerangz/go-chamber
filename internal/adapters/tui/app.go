package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aymanbagabas/go-osc52/v2"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type screen int

const (
	screenSetup screen = iota
	screenServers
	screenConnecting
	screenFolders
	screenSessions
	screenChat
)

type modalKind int

const (
	modalNone modalKind = iota
	modalNewSession
	modalModel
	modalMode
	modalTransport
	modalHelp
)

// Options configures a chamber TUI session.
type Options struct {
	Store             remoteclient.ConfigStore
	Dialer            remoteclient.Dialer
	Server            string
	Dir               string
	SessionID         domain.SessionID
	Last              bool
	NewSession        bool
	Agent             domain.AgentKind
	Model             string
	Effort            string
	PermissionMode    string
	TransportOverride remoteclient.TransportMode
}

// Run starts the full-screen alt-screen Bubble Tea program.
func Run(opts Options) error {
	m, err := NewModel(opts)
	if err != nil {
		return err
	}
	defer m.Close()
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err = p.Run()
	return err
}

// Internal Bubble Tea messages
type (
	connectedMsg struct {
		profile remoteclient.ServerProfile
		backend remoteclient.Backend
		err     error
	}
	foldersLoadedMsg struct {
		listing  app.FolderListing
		sessions []domain.SessionSnapshot
		pending  []domain.Request
		quotas   []domain.QuotaSnapshot
		err      error
	}
	sessionsLoadedMsg struct {
		sessions []domain.SessionSnapshot
		pending  []domain.Request
		err      error
	}
	sessionAttachedMsg struct {
		session  domain.SessionSnapshot
		page     remoteclient.HistoryPage
		pending  []domain.Request
		commands []app.Command
		err      error
	}
	historyPrependedMsg struct {
		page remoteclient.HistoryPage
		err  error
	}
	resyncedMsg struct {
		events  []domain.Event
		pending []domain.Request
		err     error
	}
	modelsLoadedMsg struct {
		agent  domain.AgentKind
		models []app.ModelInfo
		err    error
	}
	filesCompletedMsg struct {
		query string
		files []app.FileMatch
	}
	streamMsg struct {
		ev remoteclient.StreamEvent
		ok bool
	}
	actionResultMsg struct {
		notice string
		err    error
		sess   *domain.SessionSnapshot
	}
)

type completionItem struct {
	label string
	desc  string
	value string
}

// Model is the root Bubble Tea model for chamber.
type Model struct {
	opts   Options
	styles styles
	width  int
	height int

	cfg   remoteclient.Config
	state remoteclient.LocalState

	screen     screen
	prevScreen screen
	modal      modalKind

	profile       remoteclient.ServerProfile
	backend       remoteclient.Backend
	transportStat remoteclient.TransportStatus
	connectingMsg string

	// Server setup form
	setupInputs []textinput.Model
	setupFocus  int
	setupErr    string

	// Server picker
	serverNames  []string
	serverCursor int

	// Folder picker
	remoteHome    string
	folderListing app.FolderListing
	recentFolders []remoteclient.RecentFolder
	folderCursor  int
	folderScroll  int
	showHidden    bool
	pathInputMode bool
	pathInput     textinput.Model

	// Session picker
	currentDir      string
	allSessions     []domain.SessionSnapshot
	pendingAll      []domain.Request
	filteredSess    []domain.SessionSnapshot
	sessionCursor   int
	sessionScroll   int
	includeArchived bool
	filterMode      bool
	filterInput     textinput.Model

	// New session / Model / Mode modals
	newAgents   []domain.AgentKind
	newAgentIdx int
	modelList   []app.ModelInfo
	modelCursor int
	modelScroll int
	effortOpts  []string
	effortIdx   int
	modeOpts    []string
	modeCursor  int
	modalField  int // 0=agent, 1=model, 2=effort, 3=mode

	// Chat workspace
	transcript       *remoteclient.Transcript
	viewport         viewport.Model
	followTail       bool
	unseenNew        bool
	loadingHistory   bool
	autoHistoryLoads int
	composer         textarea.Model
	reqPanel         requestPanel
	remoteCmds       []app.Command
	quotas           map[domain.AgentKind]domain.QuotaSnapshot

	// Autocomplete popup (@file or /cmd)
	compActive bool
	compKind   string // "@" or "/"
	compItems  []completionItem
	compCursor int

	notice string
	errMsg string
}

func NewModel(opts Options) (*Model, error) {
	cfg, err := opts.Store.LoadConfig()
	if err != nil {
		return nil, err
	}
	st, err := opts.Store.LoadState()
	if err != nil {
		return nil, err
	}

	ta := textarea.New()
	ta.Placeholder = "Message agent… (@file, /command, Alt+Enter newline)"
	ta.CharLimit = 32000
	ta.SetHeight(3)
	ta.ShowLineNumbers = false
	ta.Focus()

	pi := textinput.New()
	pi.Placeholder = "~/path/on/remote/server"
	pi.Width = 50

	fi := textinput.New()
	fi.Placeholder = "Filter sessions…"
	fi.Width = 40

	m := &Model{
		opts:        opts,
		styles:      defaultStyles(),
		width:       100,
		height:      32,
		cfg:         cfg,
		state:       st,
		viewport:    viewport.New(96, 20),
		followTail:  true,
		composer:    ta,
		reqPanel:    newRequestPanel(),
		pathInput:   pi,
		filterInput: fi,
		newAgents:   []domain.AgentKind{domain.AgentClaude, domain.AgentCodex, domain.AgentOpenCode, domain.AgentNative},
		effortOpts:  []string{"", "low", "medium", "high"},
		quotas:      make(map[domain.AgentKind]domain.QuotaSnapshot),
	}
	m.initSetupInputs(remoteclient.ServerProfile{Transport: remoteclient.TransportAuto})
	m.serverNames = m.cfg.ServerNames()

	if len(m.serverNames) == 0 {
		m.screen = screenSetup
		return m, nil
	}

	explicit := opts.Server
	if explicit == "" && opts.Last {
		explicit = st.LastServer
	}
	profile, err := m.cfg.ResolveServer(explicit, st)
	if err != nil {
		m.screen = screenServers
		m.errMsg = err.Error()
		return m, nil
	}
	if opts.TransportOverride != "" {
		profile.Transport = opts.TransportOverride
	}
	m.profile = profile
	m.screen = screenConnecting
	m.connectingMsg = fmt.Sprintf("Connecting to %s (%s)…", profile.Name, profile.EffectiveTransport())
	return m, nil
}

func (m *Model) Close() {
	if m.backend != nil {
		_ = m.backend.Close()
		m.backend = nil
	}
}

func (m *Model) Init() tea.Cmd {
	if m.screen == screenConnecting {
		return m.connectCmd(m.profile)
	}
	if m.screen == screenSetup {
		return textinput.Blink
	}
	return nil
}

func (m *Model) initSetupInputs(p remoteclient.ServerProfile) {
	specs := []struct{ placeholder, value string }{
		{"Server name (e.g. homechamber)", p.Name},
		{"Server URL (e.g. https://home.example.com — optional if signaling URL set)", p.URL},
		{"Access token (or path starting with ~ or / for token_file)", firstNonEmpty(p.Token, p.TokenFile)},
		{"Transport: auto | webrtc | http", string(p.EffectiveTransport())},
		{"Optional Rendezvous Signaling URL (e.g. https://signal.example.com)", p.SignalingURL},
	}
	m.setupInputs = make([]textinput.Model, len(specs))
	for i, sp := range specs {
		ti := textinput.New()
		ti.Placeholder = sp.placeholder
		ti.SetValue(sp.value)
		ti.Width = 64
		if i == 2 && p.TokenFile == "" && !strings.HasPrefix(sp.value, "/") && !strings.HasPrefix(sp.value, "~") {
			ti.EchoMode = textinput.EchoPassword
		}
		m.setupInputs[i] = ti
	}
	m.setupFocus = 0
	m.setupInputs[0].Focus()
	m.setupErr = ""
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (m *Model) connectCmd(profile remoteclient.ServerProfile) tea.Cmd {
	return func() tea.Msg {
		token, err := m.opts.Store.ResolveToken(profile)
		if err != nil {
			return connectedMsg{profile: profile, err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), profile.EffectiveWebRTCTimeout()+10*time.Second)
		defer cancel()
		b, err := m.opts.Dialer.Connect(ctx, profile, token)
		return connectedMsg{profile: profile, backend: b, err: err}
	}
}

func (m *Model) waitStreamCmd() tea.Cmd {
	b := m.backend
	if b == nil {
		return nil
	}
	ch := b.Events()
	return func() tea.Msg {
		ev, ok := <-ch
		return streamMsg{ev: ev, ok: ok}
	}
}

const (
	remoteCallTimeout   = 30 * time.Second
	maxAutoHistoryLoads = 4
)

func (m *Model) loadFoldersCmd(dir string) tea.Cmd {
	b := m.backend
	hidden := m.showHidden
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), remoteCallTimeout)
		defer cancel()
		var (
			listing  app.FolderListing
			listErr  error
			sessions []domain.SessionSnapshot
			pending  []domain.Request
			quotas   []domain.QuotaSnapshot
			wg       sync.WaitGroup
		)
		wg.Add(4)
		go func() { defer wg.Done(); listing, listErr = b.ListFolders(ctx, dir, hidden) }()
		go func() { defer wg.Done(); sessions, _ = b.ListSessions(ctx) }()
		go func() { defer wg.Done(); pending, _ = b.PendingRequests(ctx) }()
		go func() { defer wg.Done(); quotas, _ = b.ListQuotas(ctx) }()
		wg.Wait()
		if listErr != nil {
			return foldersLoadedMsg{err: listErr}
		}
		return foldersLoadedMsg{listing: listing, sessions: sessions, pending: pending, quotas: quotas}
	}
}

func (m *Model) loadSessionsCmd() tea.Cmd {
	b := m.backend
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), remoteCallTimeout)
		defer cancel()
		var (
			sessions []domain.SessionSnapshot
			sessErr  error
			pending  []domain.Request
			wg       sync.WaitGroup
		)
		wg.Add(2)
		go func() { defer wg.Done(); sessions, sessErr = b.ListSessions(ctx) }()
		go func() { defer wg.Done(); pending, _ = b.PendingRequests(ctx) }()
		wg.Wait()
		if sessErr != nil {
			return sessionsLoadedMsg{err: sessErr}
		}
		return sessionsLoadedMsg{sessions: sessions, pending: pending}
	}
}

func (m *Model) attachSessionCmd(id domain.SessionID) tea.Cmd {
	b := m.backend
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), remoteCallTimeout)
		defer cancel()
		var (
			sess    domain.SessionSnapshot
			sessErr error
			page    remoteclient.HistoryPage
			pageErr error
			pending []domain.Request
			cmds    []app.Command
			wg      sync.WaitGroup
		)
		wg.Add(4)
		go func() { defer wg.Done(); sess, sessErr = b.GetSession(ctx, id) }()
		go func() { defer wg.Done(); page, pageErr = b.SessionEventsPage(ctx, id, 0, 100) }()
		go func() { defer wg.Done(); pending, _ = b.PendingRequests(ctx) }()
		go func() { defer wg.Done(); cmds, _ = b.ListCommands(ctx, id) }()
		wg.Wait()
		if sessErr != nil {
			return sessionAttachedMsg{err: sessErr}
		}
		if pageErr != nil {
			return sessionAttachedMsg{err: pageErr}
		}
		return sessionAttachedMsg{session: sess, page: page, pending: pending, commands: cmds}
	}
}

func (m *Model) loadModelsCmd(agent domain.AgentKind, cwd string) tea.Cmd {
	b := m.backend
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		models, err := b.ListModels(ctx, agent, cwd)
		return modelsLoadedMsg{agent: agent, models: models, err: err}
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeComponents()
		return m, nil

	case connectedMsg:
		return m.handleConnected(msg)

	case foldersLoadedMsg:
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			return m, nil
		}
		m.errMsg = ""
		m.folderListing = msg.listing
		if msg.listing.Home != "" {
			m.remoteHome = msg.listing.Home
		}
		if msg.sessions != nil {
			m.allSessions = msg.sessions
		}
		if msg.pending != nil {
			m.pendingAll = msg.pending
		}
		for _, q := range msg.quotas {
			m.quotas[q.Agent] = q
		}
		m.recentFolders = remoteclient.SummarizeRecentFolders(m.allSessions, m.pendingAll, m.state.Servers[m.profile.Name].RecentDirs)
		if m.folderCursor >= m.folderItemCount() {
			m.folderCursor = 0
		}
		return m, nil

	case sessionsLoadedMsg:
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			return m, nil
		}
		m.allSessions = msg.sessions
		m.pendingAll = msg.pending
		m.rebuildFilteredSessions()
		return m, nil

	case sessionAttachedMsg:
		if msg.err != nil {
			m.notice = ""
			m.errMsg = msg.err.Error()
			if m.screen == screenConnecting {
				m.screen = screenFolders
				return m, m.loadFoldersCmd("")
			}
			return m, nil
		}
		m.errMsg = ""
		m.notice = ""
		m.currentDir = msg.session.Cwd
		m.remoteCmds = msg.commands
		m.transcript = remoteclient.NewTranscript(msg.session)
		for k, q := range m.quotas {
			m.transcript.Quotas[k] = q
		}
		m.transcript.ApplyInitialPage(msg.page)
		for _, r := range msg.pending {
			if r.SessionID == msg.session.ID && r.State == domain.RequestPending {
				m.transcript.Requests[r.ID] = r
			}
		}
		m.reqPanel.Sync(m.transcript.PendingRequests())
		m.backend.SetSubscribedSession(msg.session.ID)
		m.state.RecordSession(m.profile.Name, msg.session.Cwd, msg.session.ID)
		_ = m.opts.Store.SaveState(m.state)
		m.screen = screenChat
		m.modal = modalNone
		m.followTail = true
		m.unseenNew = false
		m.loadingHistory = false
		m.autoHistoryLoads = 0
		m.refreshViewport()
		m.composer.Focus()
		return m, m.autoFillHistoryCmd()

	case historyPrependedMsg:
		m.loadingHistory = false
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			return m, nil
		}
		if m.transcript != nil {
			m.transcript.PrependPage(msg.page)
			if m.followTail {
				m.refreshViewport()
			} else {
				m.refreshViewportPreserveTop()
			}
			return m, m.autoFillHistoryCmd()
		}
		return m, nil

	case resyncedMsg:
		if msg.err != nil || m.transcript == nil {
			return m, nil
		}
		for _, ev := range msg.events {
			m.transcript.Apply(ev)
		}
		clear(m.transcript.Requests)
		for _, r := range msg.pending {
			if r.SessionID == m.transcript.Session.ID && r.State == domain.RequestPending {
				m.transcript.Requests[r.ID] = r
			}
		}
		m.reqPanel.Sync(m.transcript.PendingRequests())
		m.refreshViewport()
		return m, nil

	case modelsLoadedMsg:
		if msg.err == nil {
			m.modelList = msg.models
			if m.modelCursor >= len(m.modelList)+1 {
				m.modelCursor = 0
			}
		}
		return m, nil

	case filesCompletedMsg:
		if m.compActive && m.compKind == "@" {
			m.compItems = make([]completionItem, 0, len(msg.files))
			for _, f := range msg.files {
				m.compItems = append(m.compItems, completionItem{label: "@" + f.Path, value: "@" + f.Path})
			}
			if len(m.compItems) == 0 {
				m.compActive = false
			}
			m.compCursor = 0
		}
		return m, nil

	case actionResultMsg:
		if msg.err != nil {
			m.errMsg = msg.err.Error()
		} else {
			m.errMsg = ""
			if msg.notice != "" {
				m.notice = msg.notice
			}
			if msg.sess != nil && m.transcript != nil && m.transcript.Session.ID == msg.sess.ID {
				m.transcript.Session = *msg.sess
			}
		}
		return m, nil

	case streamMsg:
		if !msg.ok {
			return m, nil
		}
		var cmds []tea.Cmd
		if msg.ev.Status != nil {
			m.transportStat = *msg.ev.Status
		}
		if msg.ev.Event != nil {
			if msg.ev.Event.Type == domain.EventQuota && msg.ev.Event.Quota != nil {
				m.quotas[msg.ev.Event.Quota.Agent] = *msg.ev.Event.Quota
			}
			if m.transcript != nil {
				m.transcript.Apply(*msg.ev.Event)
				m.reqPanel.Sync(m.transcript.PendingRequests())
				m.refreshViewport()
			}
		}
		if msg.ev.ResyncRequired && m.transcript != nil && m.backend != nil {
			id := m.transcript.Session.ID
			since := m.transcript.LastSeq
			b := m.backend
			cmds = append(cmds, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), remoteCallTimeout)
				defer cancel()
				evs, err := b.SessionEventsSince(ctx, id, since)
				pending, _ := b.PendingRequests(ctx)
				return resyncedMsg{events: evs, pending: pending, err: err}
			})
		}
		cmds = append(cmds, m.waitStreamCmd())
		return m, tea.Batch(cmds...)

	case tea.KeyMsg:
		if msg.String() == "ctrl+q" {
			m.Close()
			return m, tea.Quit
		}
		if m.modal != modalNone {
			return m.updateModal(msg)
		}
		switch m.screen {
		case screenSetup:
			return m.updateSetup(msg)
		case screenServers:
			return m.updateServers(msg)
		case screenConnecting:
			if msg.String() == "esc" {
				m.screen = screenServers
				m.serverNames = m.cfg.ServerNames()
			}
			return m, nil
		case screenFolders:
			return m.updateFolders(msg)
		case screenSessions:
			return m.updateSessions(msg)
		case screenChat:
			return m.updateChat(msg)
		}
	}
	return m, nil
}

func (m *Model) handleConnected(msg connectedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.errMsg = fmt.Sprintf("Failed to connect to %s: %v", msg.profile.Name, msg.err)
		m.screen = screenServers
		m.serverNames = m.cfg.ServerNames()
		return m, nil
	}
	if m.backend != nil {
		_ = m.backend.Close()
	}
	m.profile = msg.profile
	m.backend = msg.backend
	m.transportStat = msg.backend.Status()
	m.errMsg = ""
	m.state.LastServer = msg.profile.Name
	_ = m.opts.Store.SaveState(m.state)

	streamCmd := m.waitStreamCmd()

	// Apply startup flags on first connect only.
	if m.opts.SessionID != "" {
		id := m.opts.SessionID
		m.opts.SessionID = ""
		return m, tea.Batch(streamCmd, m.attachSessionCmd(id))
	}
	if m.opts.Last {
		m.opts.Last = false
		if lastID := m.state.Servers[msg.profile.Name].LastSessionID; lastID != "" {
			return m, tea.Batch(streamCmd, m.attachSessionCmd(lastID))
		}
	}
	if m.opts.NewSession && m.opts.Dir != "" {
		dir := m.opts.Dir
		agent := m.opts.Agent
		if agent == "" {
			agent = m.profile.DefaultAgent
		}
		if agent == "" {
			agent = domain.AgentClaude
		}
		params := remoteclient.CreateSessionParams{
			Agent:          agent,
			Cwd:            dir,
			Model:          m.opts.Model,
			Effort:         m.opts.Effort,
			PermissionMode: m.opts.PermissionMode,
		}
		m.opts.NewSession = false
		m.opts.Dir = ""
		b := m.backend
		return m, tea.Batch(streamCmd, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			sess, err := b.CreateSession(ctx, params)
			if err != nil {
				return sessionAttachedMsg{err: err}
			}
			return sessionAttachedMsg{session: sess}
		})
	}
	if m.opts.Dir != "" {
		m.currentDir = m.opts.Dir
		m.opts.Dir = ""
		m.screen = screenSessions
		return m, tea.Batch(streamCmd, m.loadSessionsCmd())
	}

	m.screen = screenFolders
	return m, tea.Batch(streamCmd, m.loadFoldersCmd(""))
}

func (m *Model) resizeComponents() {
	m.composer.SetWidth(max(20, m.width-4))
	vpHeight := max(5, m.height-11)
	if m.reqPanel.active {
		vpHeight = max(4, vpHeight-6)
	}
	m.viewport.Width = max(20, m.width-2)
	m.viewport.Height = vpHeight
	m.refreshViewport()
}

func (m *Model) refreshViewport() {
	if m.transcript == nil {
		return
	}
	wasBottom := m.followTail || m.viewport.AtBottom()
	content := RenderTranscript(m.transcript, m.viewport.Width-2, m.styles)
	m.viewport.SetContent(content)
	if wasBottom {
		m.viewport.GotoBottom()
		m.unseenNew = false
	} else {
		m.unseenNew = true
	}
}

func (m *Model) refreshViewportPreserveTop() {
	if m.transcript == nil {
		return
	}
	prevLines := m.viewport.TotalLineCount()
	content := RenderTranscript(m.transcript, m.viewport.Width-2, m.styles)
	m.viewport.SetContent(content)
	delta := m.viewport.TotalLineCount() - prevLines
	if delta > 0 {
		m.viewport.SetYOffset(m.viewport.YOffset + delta)
	}
}

func (m *Model) folderItemCount() int {
	n := len(m.recentFolders)
	if m.folderListing.Parent != "" {
		n++
	}
	return n + len(m.folderListing.Folders)
}

func (m *Model) rebuildFilteredSessions() {
	m.filteredSess = remoteclient.FilterSessionsForFolder(m.allSessions, m.currentDir, m.includeArchived, m.filterInput.Value())
	if m.sessionCursor > len(m.filteredSess) {
		m.sessionCursor = 0
		m.sessionScroll = 0
	}
}

func adjustScroll(offset, cursor, visible, total int) int {
	if visible < 1 {
		visible = 1
	}
	if total <= visible {
		return 0
	}
	if cursor < offset {
		offset = cursor
	}
	if cursor >= offset+visible {
		offset = cursor - visible + 1
	}
	if offset > total-visible {
		offset = total - visible
	}
	if offset < 0 {
		offset = 0
	}
	return offset
}

func (m *Model) openNewSessionModal() tea.Cmd {
	m.modal = modalNewSession
	m.modalField = 0
	m.newAgentIdx = 0
	if m.profile.DefaultAgent != "" {
		for i, a := range m.newAgents {
			if a == m.profile.DefaultAgent {
				m.newAgentIdx = i
				break
			}
		}
	}
	m.modelCursor = 0
	m.effortIdx = 0
	m.modeOpts = permissionModesFor(m.newAgents[m.newAgentIdx])
	m.modeCursor = 0
	return m.loadModelsCmd(m.newAgents[m.newAgentIdx], m.currentDir)
}

func permissionModesFor(agent domain.AgentKind) []string {
	switch agent {
	case domain.AgentClaude:
		return []string{"", "default", "acceptEdits", "plan", "bypassPermissions"}
	case domain.AgentCodex:
		return []string{"", "read-only", "auto", "full-access"}
	case domain.AgentNative:
		return []string{"", "read-only", "auto", "safety-net", "full-access"}
	default:
		return []string{""}
	}
}

func (m *Model) copyLastAssistant() {
	if m.transcript == nil {
		return
	}
	for i := len(m.transcript.Items) - 1; i >= 0; i-- {
		if m.transcript.Items[i].Kind == domain.ItemAssistantMessage && m.transcript.Items[i].Text != "" {
			_, _ = osc52.New(m.transcript.Items[i].Text).WriteTo(os.Stderr)
			m.notice = "Copied last assistant message via OSC52"
			return
		}
	}
	m.notice = "No assistant message to copy"
}

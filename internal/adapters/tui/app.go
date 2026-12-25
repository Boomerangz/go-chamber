package tui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aymanbagabas/go-osc52/v2"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/app/remoteclient"
	"github.com/igorzygin/dsx/internal/domain"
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
	modalPalette
	modalDiff
	modalContext
	modalSendError
)

const (
	remoteCallTimeout   = 30 * time.Second
	maxAutoHistoryLoads = 4
	sidebarMinWidth     = 116
	sidebarWidth        = 32
)

// Options configures a dsx-tui session.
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
		server   string
		session  domain.SessionSnapshot
		page     remoteclient.HistoryPage
		pending  []domain.Request
		commands []app.Command
		err      error
	}
	historyPrependedMsg struct {
		key  chatKey
		page remoteclient.HistoryPage
		err  error
	}
	resyncedMsg struct {
		key     chatKey
		events  []domain.Event
		pending []domain.Request
		err     error
	}
	modelsLoadedMsg struct {
		agent  domain.AgentKind
		models []app.ModelInfo
		id     int
		err    error
	}
	filesCompletedMsg struct {
		key   chatKey
		query string
		files []app.FileMatch
	}
	streamMsg struct {
		server string
		ev     remoteclient.StreamEvent
		ok     bool
	}
	actionResultMsg struct {
		notice string
		err    error
		sess   *domain.SessionSnapshot
	}
	toastExpireMsg struct {
		id int
	}
)

type completionItem struct {
	label string
	desc  string
	value string
}

// Model is the root Bubble Tea model for dsx-tui.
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
	connectStart  time.Time

	// Live spinner & toasts
	spinner       spinner.Model
	mouseEnabled  bool
	toastID       int
	notice        string
	errMsg        string
	attachingSess bool

	// Server setup form
	setupInputs   []textinput.Model
	setupFocus    int
	setupAdvanced bool
	setupErr      string

	// Server picker
	serverNames  []string
	serverCursor int

	// Folder picker
	remoteHome     string
	folderListing  app.FolderListing
	recentFolders  []remoteclient.RecentFolder
	folderCursor   int
	folderScroll   int
	showHidden     bool
	pathInputMode  bool
	pathInput      textinput.Model
	folderFilter   textinput.Model
	folderFilterOn bool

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

	// New session / Model / Mode / Palette / Diff modals
	newAgents     []domain.AgentKind
	newAgentIdx   int
	modelList     []app.ModelInfo
	modelCursor   int
	modelScroll   int
	modelFilter   textinput.Model
	modelLoading  bool
	modelLoadErr  error
	modelLoadID   int
	effortOpts    []string
	effortIdx     int
	modeOpts      []string
	modeCursor    int
	modalField    int
	paletteInput  textinput.Model
	paletteCursor int
	paletteScroll int
	diffFiles     []DiffFile
	diffFileIdx   int
	diffScroll    int

	// Chat workspace
	transcript       *remoteclient.Transcript
	viewport         viewport.Model
	followTail       bool
	unseenNew        bool
	loadingHistory   bool
	autoHistoryLoads int
	turnStartedAt    time.Time
	sidebarOverride  *bool
	blockFocusMode   bool
	focusedBlockIdx  int
	focusedBlockID   domain.ItemID
	*chatDraft
	draftKey   chatKey
	drafts     map[chatKey]*chatDraft
	reqPanel   requestPanel
	remoteCmds []app.Command
	quotas     map[domain.AgentKind]domain.QuotaSnapshot

	// Autocomplete popup (@file or /cmd)
	compActive bool
	compKind   string
	compItems  []completionItem
	compCursor int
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

	pi := textinput.New()
	pi.Placeholder = "~/path/on/remote/server"
	pi.Width = 50

	fi := textinput.New()
	fi.Placeholder = "Filter sessions…"
	fi.Width = 40

	ff := textinput.New()
	ff.Placeholder = "Filter directories…"
	ff.Width = 40

	pal := textinput.New()
	pal.Placeholder = "Type a command or action…"
	pal.Width = 54

	sp := spinner.New()
	sp.Spinner = spinner.Dot

	m := &Model{
		opts:         opts,
		styles:       defaultStyles(),
		width:        100,
		height:       32,
		cfg:          cfg,
		state:        st,
		spinner:      sp,
		mouseEnabled: true,

		viewport:     viewport.New(96, 20),
		followTail:   true,
		chatDraft:    newChatDraft(),
		drafts:       make(map[chatKey]*chatDraft),
		modelFilter:  textinput.New(),
		reqPanel:     newRequestPanel(),
		pathInput:    pi,
		filterInput:  fi,
		folderFilter: ff,
		paletteInput: pal,
		newAgents:    []domain.AgentKind{domain.AgentClaude, domain.AgentCodex, domain.AgentOpenCode, domain.AgentAntigravity, domain.AgentNative},
		effortOpts:   []string{"", "low", "medium", "high", "xhigh"},
		quotas:       make(map[domain.AgentKind]domain.QuotaSnapshot),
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
	m.connectStart = time.Now()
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
		return tea.Batch(m.connectCmd(m.profile), m.spinner.Tick)
	}
	if m.screen == screenSetup {
		return textinput.Blink
	}
	return nil
}

func (m *Model) isSpinning() bool {
	if m.screen == screenConnecting || m.attachingSess || m.loadingHistory {
		return true
	}
	return m.transcript != nil && m.transcript.Session.Status == domain.StatusRunning
}

func (m *Model) setToast(msg string) tea.Cmd {
	m.notice = msg
	m.toastID++
	id := m.toastID
	return tea.Tick(3*time.Second, func(time.Time) tea.Msg {
		return toastExpireMsg{id: id}
	})
}

func (m *Model) initSetupInputs(p remoteclient.ServerProfile) {
	specs := []struct{ placeholder, value string }{
		{"Server name (e.g. homedsx)", p.Name},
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
	m.setupAdvanced = p.SignalingURL != "" || (p.Transport != "" && p.Transport != remoteclient.TransportAuto)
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
	server := m.profile.Name
	return func() tea.Msg {
		ev, ok := <-ch
		return streamMsg{server: server, ev: ev, ok: ok}
	}
}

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
	b, server := m.backend, m.profile.Name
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
			return sessionAttachedMsg{server: server, err: sessErr}
		}
		if pageErr != nil {
			return sessionAttachedMsg{server: server, err: pageErr}
		}
		return sessionAttachedMsg{server: server, session: sess, page: page, pending: pending, commands: cmds}
	}
}

func (m *Model) loadModelsCmd(agent domain.AgentKind, cwd string) tea.Cmd {
	b := m.backend
	m.modelLoading = true
	m.modelLoadErr = nil
	m.modelList = nil
	m.modelLoadID++
	loadID := m.modelLoadID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		models, err := b.ListModels(ctx, agent, cwd)
		return modelsLoadedMsg{agent: agent, models: models, id: loadID, err: err}
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.resizeComponents()
		return m, nil

	case spinner.TickMsg:
		if !m.isSpinning() {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		if m.screen == screenChat && m.transcript != nil && m.transcript.Session.Status == domain.StatusRunning {
			m.refreshViewport()
		}
		return m, cmd

	case toastExpireMsg:
		if msg.id == m.toastID {
			m.notice = ""
			m.syncChatLayout()
		}
		return m, nil

	case tea.MouseMsg:
		return m.handleMouse(msg)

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
			m.folderScroll = 0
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
		if msg.server != "" && msg.server != m.profile.Name {
			return m, nil
		}
		m.attachingSess = false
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
		m.activateDraft(msg.session.ID)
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
		if m.transcript.Session.Status == domain.StatusRunning {
			m.turnStartedAt = time.Now()
		}
		m.reqPanel = newRequestPanel()
		m.reqPanel.Sync(m.transcript.PendingRequests())
		m.backend.SetSubscribedSession(msg.session.ID)
		m.state.RecordSession(m.profile.Name, msg.session.Cwd, msg.session.ID)
		_ = m.opts.Store.SaveState(m.state)
		m.screen = screenChat
		m.modal = modalNone
		m.blockFocusMode = false
		m.focusedBlockID = ""
		m.followTail = true
		m.unseenNew = false
		m.loadingHistory = false
		m.autoHistoryLoads = 0
		m.syncChatLayout()
		m.refreshViewport()
		m.composer.Focus()
		var cmds []tea.Cmd
		if af := m.autoFillHistoryCmd(); af != nil {
			cmds = append(cmds, af)
		}
		if m.isSpinning() {
			cmds = append(cmds, m.spinner.Tick)
		}
		return m, tea.Batch(cmds...)

	case historyPrependedMsg:
		if msg.key != (chatKey{}) && msg.key != m.draftKey {
			return m, nil
		}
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
		if msg.err != nil || m.transcript == nil || (msg.key != (chatKey{}) && msg.key != m.draftKey) {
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
		m.syncChatLayout()
		m.refreshViewport()
		return m, nil

	case modelsLoadedMsg:
		if msg.id == m.modelLoadID {
			m.modelLoading = false
			m.modelLoadErr = msg.err
			m.modelList = msg.models
			if m.modal == modalModel {
				for i, model := range m.filteredModels() {
					if model == m.transcript.Session.Model {
						m.modelCursor = i
						break
					}
				}
			}
		}
		return m, nil

	case filesCompletedMsg:
		if msg.key != m.draftKey {
			return m, nil
		}
		if query, ok := fileCompletionQuery(m.composer.Value()); ok && query == msg.query && m.compActive && m.compKind == "@" {
			m.compItems = make([]completionItem, 0, len(msg.files))
			for _, f := range msg.files {
				m.compItems = append(m.compItems, completionItem{label: "@" + f.Path, value: "@" + f.Path})
			}
			if len(m.compItems) == 0 {
				m.compActive = false
			}
			m.compCursor = 0
			m.syncChatLayout()
		}
		return m, nil

	case sendResultMsg:
		m.finishSend(msg)
		return m, nil

	case requestResultMsg:
		if m.draftKey == msg.key && m.reqPanel.active && m.reqPanel.req.ID == msg.id {
			m.reqPanel.responding = msg.err == nil
			if msg.err != nil {
				m.errMsg = shortSendError(msg.err)
			}
			m.syncChatLayout()
		}
		return m, nil

	case actionResultMsg:
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			m.syncChatLayout()
			return m, nil
		}
		m.errMsg = ""
		if msg.sess != nil && m.transcript != nil && m.transcript.Session.ID == msg.sess.ID {
			m.transcript.Session = *msg.sess
		}
		if msg.notice != "" {
			cmd := m.setToast(msg.notice)
			m.syncChatLayout()
			return m, cmd
		}
		return m, nil

	case streamMsg:
		if !msg.ok || (msg.server != "" && msg.server != m.profile.Name) {
			return m, nil
		}
		var cmds []tea.Cmd
		if msg.ev.Status != nil {
			m.transportStat = *msg.ev.Status
			m.syncChatLayout()
		}
		if msg.ev.Event != nil {
			if msg.ev.Event.Type == domain.EventQuota && msg.ev.Event.Quota != nil {
				m.quotas[msg.ev.Event.Quota.Agent] = *msg.ev.Event.Quota
			}
			if m.transcript != nil {
				wasRunning := m.transcript.Session.Status == domain.StatusRunning
				m.transcript.Apply(*msg.ev.Event)
				if !wasRunning && m.transcript.Session.Status == domain.StatusRunning {
					m.turnStartedAt = time.Now()
					cmds = append(cmds, m.spinner.Tick)
				}
				m.reqPanel.Sync(m.transcript.PendingRequests())
				m.syncChatLayout()
				m.refreshViewport()
			}
		}
		if msg.ev.ResyncRequired && m.transcript != nil && m.backend != nil {
			key := m.draftKey
			since := m.transcript.LastSeq
			b := m.backend
			cmds = append(cmds, func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), remoteCallTimeout)
				defer cancel()
				evs, err := b.SessionEventsSince(ctx, key.id, since)
				pending, _ := b.PendingRequests(ctx)
				return resyncedMsg{key: key, events: evs, pending: pending, err: err}
			})
		}
		cmds = append(cmds, m.waitStreamCmd())
		return m, tea.Batch(cmds...)

	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+q":
			m.Close()
			return m, tea.Quit
		case "alt+m":
			return m.toggleMouse()
		case "ctrl+c":
			if m.modal == modalNone && m.screen != screenChat && m.transcript == nil &&
				!m.folderFilterOn && !m.filterMode && !m.pathInputMode {
				m.Close()
				return m, tea.Quit
			}
			if m.modal != modalNone || m.screen != screenChat || m.reqPanel.active || m.blockFocusMode {
				msg = tea.KeyMsg{Type: tea.KeyEsc}
			}
		}
		if m.modal != modalNone {
			return m.updateModal(msg)
		}
		// Global Command Palette from any connected screen (unless typing in setup form).
		if (msg.String() == "ctrl+p" || msg.String() == "ctrl+k") && m.backend != nil && m.screen != screenSetup && (m.screen != screenChat || !m.reqPanel.active) {
			return m, m.openCommandPalette()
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

func (m *Model) toggleMouse() (tea.Model, tea.Cmd) {
	m.mouseEnabled = !m.mouseEnabled
	if m.mouseEnabled {
		return m, tea.Batch(tea.EnableMouseCellMotion, m.setToast("Mouse scroll ON (Shift+drag to select)"))
	}
	return m, tea.Batch(tea.DisableMouse, m.setToast("Mouse scroll OFF (native text selection ON)"))
}

func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	up := msg.Button == tea.MouseButtonWheelUp
	down := msg.Button == tea.MouseButtonWheelDown
	if !up && !down {
		return m, nil
	}
	if m.modal != modalNone {
		switch m.modal {
		case modalPalette:
			items := m.filteredPaletteActions()
			visible := max(4, min(12, m.height-12))
			if up && m.paletteCursor > 0 {
				m.paletteCursor--
			} else if down && m.paletteCursor < len(items)-1 {
				m.paletteCursor++
			}
			m.paletteScroll = adjustScroll(m.paletteScroll, m.paletteCursor, visible, len(items))
		case modalModel:
			total := len(m.filteredModels())
			if up && m.modelCursor > 0 {
				m.modelCursor--
			} else if down && m.modelCursor < total-1 {
				m.modelCursor++
			}
			m.modelScroll = adjustScroll(m.modelScroll, m.modelCursor, max(1, m.height-12), total)
		case modalDiff:
			if up {
				m.diffScroll = max(0, m.diffScroll-3)
			} else {
				m.diffScroll += 3
			}
		}
		return m, nil
	}

	switch m.screen {
	case screenChat:
		if m.reqPanel.active && m.reqPanel.showPayload {
			if up {
				m.reqPanel.payloadOffset = max(0, m.reqPanel.payloadOffset-3)
			} else {
				m.reqPanel.payloadOffset += 3
			}
			return m, nil
		}
		if m.compActive && len(m.compItems) > 0 && !m.reqPanel.active {
			if up {
				m.compCursor = max(0, m.compCursor-1)
			} else {
				m.compCursor = min(len(m.compItems)-1, m.compCursor+1)
			}
			return m, nil
		}
		if up {
			m.followTail = false
			m.viewport.ScrollUp(3)
			return m, m.maybeLoadOlderHistory()
		}
		m.viewport.ScrollDown(3)
		if m.viewport.AtBottom() {
			m.followTail = true
			m.unseenNew = false
			m.syncChatLayout()
		}
	case screenSessions:
		if up {
			m.sessionCursor = max(0, m.sessionCursor-3)
		} else {
			m.sessionCursor = min(len(m.filteredSess), m.sessionCursor+3)
		}
		m.syncSessionScroll()
	case screenFolders:
		if up {
			m.folderCursor = max(0, m.folderCursor-3)
		} else if total := m.folderItemCount(); total > 0 {
			m.folderCursor = min(total-1, m.folderCursor+3)
		}
		m.syncFolderScroll()
	case screenServers:
		if up && m.serverCursor > 0 {
			m.serverCursor--
		} else if down && m.serverCursor < len(m.serverNames)-1 {
			m.serverCursor++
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

	if m.opts.SessionID != "" {
		id := m.opts.SessionID
		m.opts.SessionID = ""
		m.attachingSess = true
		return m, tea.Batch(streamCmd, m.attachSessionCmd(id), m.spinner.Tick)
	}
	if m.opts.Last {
		m.opts.Last = false
		if lastID := m.state.Servers[msg.profile.Name].LastSessionID; lastID != "" {
			m.attachingSess = true
			return m, tea.Batch(streamCmd, m.attachSessionCmd(lastID), m.spinner.Tick)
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
		b, server := m.backend, m.profile.Name
		return m, tea.Batch(streamCmd, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), remoteCallTimeout)
			defer cancel()
			sess, err := b.CreateSession(ctx, params)
			if err != nil {
				return sessionAttachedMsg{server: server, err: err}
			}
			return sessionAttachedMsg{server: server, session: sess}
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

func (m *Model) showSidebar() bool {
	if m.width < sidebarMinWidth || m.reqPanel.active || m.transcript == nil {
		return false
	}
	if m.sidebarOverride != nil {
		return *m.sidebarOverride
	}
	tr := m.transcript
	if tr.Goal != nil || len(tr.Todos) > 0 {
		return true
	}
	for _, item := range tr.Items {
		if item.Kind == domain.ItemFileChange {
			return true
		}
	}
	return false
}

func (m *Model) toggleSidebar() {
	if m.transcript == nil {
		return
	}
	if m.width < sidebarMinWidth {
		m.modal = modalContext
		return
	}
	open := !m.showSidebar()
	m.sidebarOverride = &open
	m.resizeComponents()
}

func (m *Model) emptyChat() bool {
	return m.transcript != nil && len(m.transcript.Items) == 0 && !m.transcript.HasMoreHistory && !m.reqPanel.active
}

func (m *Model) chatPaneWidth() int {
	if m.showSidebar() {
		return m.width - sidebarWidth
	}
	if m.emptyChat() {
		return max(12, min(m.width, 84))
	}
	return max(12, m.width)
}

func (m *Model) resizeComponents() {
	m.syncChatLayout()
	m.refreshViewport()
}

func (m *Model) syncChatLayout() {
	paneW := m.chatPaneWidth()
	m.composer.SetWidth(max(8, paneW-3))
	wrapped := ansi.Wrap(m.composer.Value(), max(1, m.composer.Width()-1), "")
	lines := strings.Count(wrapped, "\n") + 1
	m.composer.SetHeight(min(max(2, m.height/3), 6, max(2, lines)))
	m.viewport.Width = max(10, paneW)
	m.viewport.Height = max(0, m.height-1-lipgloss.Height(m.chatDock()))
	if m.followTail {
		m.viewport.GotoBottom()
	}
}

func (m *Model) renderOpts() RenderOptions {
	var elapsed time.Duration
	if m.transcript != nil && m.transcript.Session.Status == domain.StatusRunning && !m.turnStartedAt.IsZero() {
		elapsed = time.Since(m.turnStartedAt)
	}
	focused := domain.ItemID("")
	if m.blockFocusMode {
		focused = m.focusedBlockID
	}
	return RenderOptions{
		Spinner:   m.spinner.View(),
		Elapsed:   elapsed,
		FocusedID: focused,
	}
}

func (m *Model) refreshViewport() {
	if m.transcript == nil {
		return
	}
	wasBottom := m.followTail || m.viewport.AtBottom()
	opts := m.renderOpts()
	focusRow := -1
	if m.blockFocusMode {
		opts.FocusRow = &focusRow
	}
	content := RenderTranscriptWithOptions(m.transcript, m.viewport.Width-2, m.styles, opts)
	m.viewport.SetContent(content)
	if focusRow >= 0 {
		if focusRow < m.viewport.YOffset || focusRow >= m.viewport.YOffset+m.viewport.Height {
			m.viewport.SetYOffset(max(0, focusRow-m.viewport.Height/3))
		}
		return
	}
	previous := m.unseenNew
	m.unseenNew = !wasBottom
	if previous != m.unseenNew {
		m.syncChatLayout()
	}
	if wasBottom {
		m.viewport.GotoBottom()
	}
}

func (m *Model) refreshViewportPreserveTop() {
	if m.transcript == nil {
		return
	}
	prevLines := m.viewport.TotalLineCount()
	content := RenderTranscriptWithOptions(m.transcript, m.viewport.Width-2, m.styles, m.renderOpts())
	m.viewport.SetContent(content)
	delta := m.viewport.TotalLineCount() - prevLines
	if delta > 0 {
		m.viewport.SetYOffset(m.viewport.YOffset + delta)
	}
}

func (m *Model) enterBlockFocus() {
	ids := CollapsibleIDs(m.transcript)
	if len(ids) == 0 {
		m.notice = "No collapsible tool blocks in this session"
		return
	}
	m.blockFocusMode = true
	m.focusedBlockIdx = len(ids) - 1
	m.focusedBlockID = ids[m.focusedBlockIdx]
	m.composer.Blur()
	m.refreshViewport()
}

func (m *Model) filteredRecentFolders() []remoteclient.RecentFolder {
	q := strings.ToLower(strings.TrimSpace(m.folderFilter.Value()))
	if q == "" {
		return m.recentFolders
	}
	var out []remoteclient.RecentFolder
	for _, rf := range m.recentFolders {
		if strings.Contains(strings.ToLower(rf.Path), q) {
			out = append(out, rf)
		}
	}
	return out
}

func (m *Model) filteredBrowseFolders() []app.Folder {
	q := strings.ToLower(strings.TrimSpace(m.folderFilter.Value()))
	if q == "" {
		return m.folderListing.Folders
	}
	var out []app.Folder
	for _, f := range m.folderListing.Folders {
		if strings.Contains(strings.ToLower(f.Name+" "+f.Path), q) {
			out = append(out, f)
		}
	}
	return out
}

func (m *Model) folderItemCount() int {
	n := len(m.filteredRecentFolders())
	if m.folderListing.Parent != "" && strings.TrimSpace(m.folderFilter.Value()) == "" {
		n++
	}
	return n + len(m.filteredBrowseFolders())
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
	m.modelScroll = 0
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
	case domain.AgentAntigravity:
		return []string{"", "plan", "default", "accept-edits", "auto"}
	case domain.AgentNative:
		return []string{"", "read-only", "auto", "safety-net", "full-access"}
	default:
		return []string{""}
	}
}

func (m *Model) copyLastAssistant() tea.Cmd {
	if m.transcript == nil {
		return nil
	}
	for i := len(m.transcript.Items) - 1; i >= 0; i-- {
		if m.transcript.Items[i].Kind == domain.ItemAssistantMessage && strings.TrimSpace(m.transcript.Items[i].Text) != "" {
			_, _ = osc52.New(m.transcript.Items[i].Text).WriteTo(os.Stderr)
			return m.setToast("Copied last assistant response (OSC52)")
		}
	}
	return m.setToast("No assistant response to copy")
}

func (m *Model) filteredModels() []string {
	query := strings.ToLower(strings.TrimSpace(m.modelFilter.Value()))
	var out []string
	defaultLabel := "agent default"
	if strings.Contains(defaultLabel, query) {
		out = append(out, "")
	}
	for _, model := range m.modelList {
		if strings.Contains(strings.ToLower(model.ID+" "+model.Name+" "+model.Provider), query) {
			out = append(out, model.ID)
		}
	}
	return out
}

package tui

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/app/remoteclient"
	"github.com/igorzygin/dsx/internal/domain"
)

type memStore struct {
	cfg   remoteclient.Config
	state remoteclient.LocalState
}

func (s *memStore) LoadConfig() (remoteclient.Config, error)    { return s.cfg, nil }
func (s *memStore) SaveConfig(c remoteclient.Config) error      { s.cfg = c; return nil }
func (s *memStore) LoadState() (remoteclient.LocalState, error) { return s.state, nil }
func (s *memStore) SaveState(st remoteclient.LocalState) error  { s.state = st; return nil }
func (s *memStore) ResolveToken(p remoteclient.ServerProfile) (string, error) {
	if p.Token != "" {
		return p.Token, nil
	}
	return "tok", nil
}

type fakeBackend struct {
	events       chan remoteclient.StreamEvent
	status       remoteclient.TransportStatus
	sessions     []domain.SessionSnapshot
	pending      []domain.Request
	sent         []string
	steered      []string
	interrupted  int
	answers      []app.RequestAnswer
	switchedMode remoteclient.TransportMode
	reconnected  int
	closed       bool
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		events: make(chan remoteclient.StreamEvent, 16),
		status: remoteclient.TransportStatus{
			Mode: remoteclient.TransportAuto, Active: "webrtc", Route: "direct", Protocol: "udp", RTT: 12 * time.Millisecond, Connected: true,
		},
		sessions: []domain.SessionSnapshot{
			{ID: "s1", Agent: domain.AgentClaude, Cwd: "/home/u/proj", Title: "Auth fix", Status: domain.StatusIdle, ActiveAt: time.Now()},
		},
	}
}

func (f *fakeBackend) Health(context.Context) error { return nil }
func (f *fakeBackend) ListFolders(_ context.Context, dir string, _ bool) (app.FolderListing, error) {
	if dir == "" {
		dir = "/home/u"
	}
	return app.FolderListing{
		Path: dir, Parent: "/home", Home: "/home/u",
		Folders: []app.Folder{{Name: "proj", Path: "/home/u/proj", Repo: true}},
	}, nil
}
func (f *fakeBackend) ListSessions(context.Context) ([]domain.SessionSnapshot, error) {
	return f.sessions, nil
}
func (f *fakeBackend) GetSession(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	for _, s := range f.sessions {
		if s.ID == id {
			return s, nil
		}
	}
	return f.sessions[0], nil
}
func (f *fakeBackend) CreateSession(_ context.Context, p remoteclient.CreateSessionParams) (domain.SessionSnapshot, error) {
	s := domain.SessionSnapshot{ID: "s-new", Agent: p.Agent, Cwd: p.Cwd, Model: p.Model, PermissionMode: p.PermissionMode, Status: domain.StatusIdle}
	f.sessions = append(f.sessions, s)
	return s, nil
}
func (f *fakeBackend) SessionEventsPage(_ context.Context, id domain.SessionID, before domain.Seq, _ int) (remoteclient.HistoryPage, error) {
	if before > 0 {
		return remoteclient.HistoryPage{
			HasMore: false,
			Events: []domain.Event{
				{Seq: 1, SessionID: id, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "old1", SessionID: id, Kind: domain.ItemUserMessage, Text: "older msg"}},
			},
		}, nil
	}
	return remoteclient.HistoryPage{
		HasMore: true,
		Events: []domain.Event{
			{Seq: 5, SessionID: id, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "u1", SessionID: id, Kind: domain.ItemUserMessage, Text: "Fix bug"}},
			{Seq: 6, SessionID: id, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "r1", SessionID: id, Kind: domain.ItemReasoning, Text: "thinking\nline2"}},
			{Seq: 7, SessionID: id, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "t1", SessionID: id, Kind: domain.ItemToolCall, Name: "Bash", Status: domain.ItemCompleted, Input: json.RawMessage(`{"command":"go test ./..."}`), Text: "ok"}},
			{Seq: 8, SessionID: id, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "fc1", SessionID: id, Kind: domain.ItemFileChange, Path: "a.go", Status: domain.ItemCompleted, Diff: "@@ -1 +1 @@\n-old\n+new"}},
			{Seq: 9, SessionID: id, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", SessionID: id, Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "# Done\n```go\nfmt.Println(1)\n```"}},
		},
	}, nil
}
func (f *fakeBackend) SessionEventsSince(context.Context, domain.SessionID, domain.Seq) ([]domain.Event, error) {
	return nil, nil
}
func (f *fakeBackend) SendMessage(_ context.Context, _ domain.SessionID, text string) error {
	f.sent = append(f.sent, text)
	return nil
}
func (f *fakeBackend) Steer(_ context.Context, _ domain.SessionID, text string) error {
	f.steered = append(f.steered, text)
	return nil
}
func (f *fakeBackend) Interrupt(context.Context, domain.SessionID) error {
	f.interrupted++
	return nil
}
func (f *fakeBackend) Continue(context.Context, domain.SessionID) error { return nil }
func (f *fakeBackend) Fork(_ context.Context, _ domain.SessionID) (domain.SessionSnapshot, error) {
	return domain.SessionSnapshot{ID: "s-fork", Agent: domain.AgentClaude, Cwd: "/home/u/proj"}, nil
}
func (f *fakeBackend) SetModel(_ context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error) {
	return domain.SessionSnapshot{ID: id, Agent: domain.AgentClaude, Cwd: "/home/u/proj", Model: model, Effort: effort}, nil
}
func (f *fakeBackend) SetPermissionMode(_ context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error) {
	return domain.SessionSnapshot{ID: id, Agent: domain.AgentClaude, Cwd: "/home/u/proj", PermissionMode: mode}, nil
}
func (f *fakeBackend) ListModels(context.Context, domain.AgentKind, string) ([]app.ModelInfo, error) {
	return []app.ModelInfo{{ID: "claude-opus-4", Name: "Opus 4"}}, nil
}
func (f *fakeBackend) PendingRequests(context.Context) ([]domain.Request, error) {
	return f.pending, nil
}
func (f *fakeBackend) RespondRequest(_ context.Context, _ domain.SessionID, _ domain.RequestID, ans app.RequestAnswer) error {
	f.answers = append(f.answers, ans)
	return nil
}
func (f *fakeBackend) CompleteFiles(context.Context, domain.SessionID, string) ([]app.FileMatch, error) {
	return []app.FileMatch{{Path: "internal/app/main.go"}}, nil
}
func (f *fakeBackend) ListCommands(context.Context, domain.SessionID) ([]app.Command, error) {
	return []app.Command{{Name: "compact", Description: "compact"}}, nil
}
func (f *fakeBackend) ListQuotas(context.Context) ([]domain.QuotaSnapshot, error) {
	return []domain.QuotaSnapshot{{Agent: domain.AgentClaude, Windows: []domain.QuotaWindow{{Name: "5h", UsedPct: 42}}}}, nil
}
func (f *fakeBackend) SetSubscribedSession(domain.SessionID)   {}
func (f *fakeBackend) Events() <-chan remoteclient.StreamEvent { return f.events }
func (f *fakeBackend) Status() remoteclient.TransportStatus    { return f.status }
func (f *fakeBackend) SetTransportMode(_ context.Context, mode remoteclient.TransportMode) error {
	f.switchedMode = mode
	return nil
}
func (f *fakeBackend) Reconnect(context.Context) error { f.reconnected++; return nil }
func (f *fakeBackend) Close() error                    { f.closed = true; return nil }

type fakeDialer struct{ backend *fakeBackend }

func (d fakeDialer) Connect(context.Context, remoteclient.ServerProfile, string) (remoteclient.Backend, error) {
	return d.backend, nil
}

func keyMsg(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "pgup":
		return tea.KeyMsg{Type: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyMsg{Type: tea.KeyPgDown}
	case "ctrl+o":
		return tea.KeyMsg{Type: tea.KeyCtrlO}
	case "ctrl+p":
		return tea.KeyMsg{Type: tea.KeyCtrlP}
	case "ctrl+b":
		return tea.KeyMsg{Type: tea.KeyCtrlB}
	case "ctrl+g":
		return tea.KeyMsg{Type: tea.KeyCtrlG}
	case "ctrl+t":
		return tea.KeyMsg{Type: tea.KeyCtrlT}
	case "ctrl+q":
		return tea.KeyMsg{Type: tea.KeyCtrlQ}
	case "ctrl+j":
		return tea.KeyMsg{Type: tea.KeyCtrlJ}
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	default:
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
}

func TestEndToEndHeadlessTUIFlow(t *testing.T) {
	store := &memStore{
		cfg: remoteclient.Config{
			DefaultServer: "home",
			Servers: map[string]remoteclient.ServerProfile{
				"home": {Name: "home", URL: "https://home.example.com", Token: "tok", Transport: remoteclient.TransportAuto},
			},
		},
	}
	fb := newFakeBackend()
	m, err := NewModel(Options{Store: store, Dialer: fakeDialer{backend: fb}})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})
	if m.screen != screenConnecting {
		t.Fatalf("initial screen = %v, want connecting", m.screen)
	}
	if !strings.Contains(m.View(), "Connecting to home") {
		t.Fatalf("unexpected connecting view: %s", m.View())
	}

	// Simulate connection + folder load (extract connectCmd from tea.Batch init).
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("expected init connect cmd")
	}
	if bm, ok := cmd().(tea.BatchMsg); ok && len(bm) > 0 {
		m.Update(bm[0]())
	} else {
		m.Update(cmd())
	}
	if m.screen != screenFolders {
		t.Fatalf("post-connect screen = %v, want folders", m.screen)
	}
	m.Update(m.loadFoldersCmd("")())
	folderView := m.View()
	if !strings.Contains(folderView, "RTC direct") || !strings.Contains(folderView, "proj") {
		t.Fatalf("folder view missing badge/proj: %s", folderView)
	}

	// Toggle hidden, type path, then open recent folder into Session Picker.
	m.Update(keyMsg("h"))
	m.Update(keyMsg("g"))
	m.Update(keyMsg("esc"))
	m.Update(keyMsg("enter")) // opens recent folder /home/u/proj
	if m.screen != screenSessions {
		t.Fatalf("screen = %v, want sessions", m.screen)
	}
	m.Update(m.loadSessionsCmd()())
	if !strings.Contains(m.View(), "+ New session") || !strings.Contains(m.View(), "Auth fix") {
		t.Fatalf("session view missing items: %s", m.View())
	}

	// Open New Session modal, step fields, then cancel back and attach s1.
	m.Update(keyMsg("n"))
	if m.modal != modalNewSession {
		t.Fatalf("expected modalNewSession")
	}
	m.Update(keyMsg("right"))
	m.Update(keyMsg("down"))
	m.Update(keyMsg("right"))
	if !strings.Contains(m.View(), "New Session") {
		t.Fatalf("new session modal view missing title")
	}
	m.Update(keyMsg("esc"))

	// Select existing session s1.
	m.Update(keyMsg("down"))
	_, attachCmd := m.Update(keyMsg("enter"))
	var autoFillCmd tea.Cmd
	if bm, ok := attachCmd().(tea.BatchMsg); ok && len(bm) > 0 {
		_, autoFillCmd = m.Update(bm[0]())
	} else {
		_, autoFillCmd = m.Update(attachCmd())
	}
	if m.screen != screenChat || m.transcript == nil {
		t.Fatalf("expected screenChat with transcript")
	}

	// Verify collapsed render vs expanded (Ctrl+O) with diff highlighting.
	chatCollapsed := m.View()
	if !strings.Contains(chatCollapsed, "▸ Reasoning") {
		t.Fatalf("chat view missing collapsed reasoning: %s", chatCollapsed)
	}
	m.Update(keyMsg("ctrl+b"))
	if !strings.Contains(m.View(), "Quota · 42% used") {
		t.Fatal("compact context panel is missing quota")
	}
	m.Update(keyMsg("esc"))
	m.Update(keyMsg("ctrl+o"))
	chatExpanded := m.View()
	if !strings.Contains(chatExpanded, "+new") || !strings.Contains(chatExpanded, "go test ./...") {
		t.Fatalf("expanded chat view missing diff/tool input: %s", chatExpanded)
	}

	// Execute auto-fill history pagination (or manual pgup) and verify older events prepend.
	if autoFillCmd != nil {
		if bm, ok := autoFillCmd().(tea.BatchMsg); ok {
			for _, sub := range bm {
				if sub != nil {
					m.Update(sub())
				}
			}
		} else {
			m.Update(autoFillCmd())
		}
	} else {
		m.viewport.SetYOffset(0)
		if _, histCmd := m.Update(keyMsg("pgup")); histCmd != nil {
			m.Update(histCmd())
		}
	}
	if m.transcript.OldestSeq != 1 || m.transcript.HasMoreHistory {
		t.Fatalf("pagination did not prepend older events: oldest=%d more=%v", m.transcript.OldestSeq, m.transcript.HasMoreHistory)
	}

	// Send normal message, then simulate running turn -> steer + Esc interrupt.
	m.composer.SetValue("Hello agent")
	_, sendCmd := m.Update(keyMsg("enter"))
	m.Update(sendCmd())
	if len(fb.sent) != 1 || fb.sent[0] != "Hello agent" {
		t.Fatalf("sent = %v", fb.sent)
	}
	m.Update(streamMsg{ok: true, ev: remoteclient.StreamEvent{Event: &domain.Event{Seq: 10, SessionID: "s1", Type: domain.EventTurnStarted}}})
	m.composer.SetValue("Change direction")
	_, steerCmd := m.Update(keyMsg("enter"))
	m.Update(steerCmd())
	if len(fb.steered) != 1 || fb.steered[0] != "Change direction" {
		t.Fatalf("steered = %v", fb.steered)
	}
	_, intCmd := m.Update(keyMsg("esc"))
	m.Update(intCmd())
	if fb.interrupted != 1 {
		t.Fatalf("interrupted = %d, want 1", fb.interrupted)
	}

	// Permission request flow: payload toggle + allow for session.
	m.Update(streamMsg{ok: true, ev: remoteclient.StreamEvent{Event: &domain.Event{
		Seq: 11, SessionID: "s1", Type: domain.EventRequestOpened,
		Request: &domain.Request{ID: "req1", SessionID: "s1", Kind: domain.RequestPermission, State: domain.RequestPending, Payload: json.RawMessage(`{"toolName":"Bash","input":{"command":"ls"}}`)},
	}}})
	if !m.reqPanel.active || !strings.Contains(m.View(), "PERMISSION REQUEST") {
		t.Fatalf("expected active permission request panel")
	}
	m.Update(keyMsg("v"))
	m.Update(keyMsg("esc"))
	_, respCmd := m.Update(keyMsg("s"))
	m.Update(respCmd())
	if len(fb.answers) != 1 || !fb.answers[0].Allow || !fb.answers[0].AllowForSession {
		t.Fatalf("permission answer = %+v", fb.answers)
	}
	m.Update(streamMsg{ok: true, ev: remoteclient.StreamEvent{Event: &domain.Event{
		Seq: 12, SessionID: "s1", Type: domain.EventRequestResolved,
		Request: &domain.Request{ID: "req1", SessionID: "s1", State: domain.RequestResolved},
	}}})

	// Multi-select question flow.
	qPayload := json.RawMessage(`{"input":{"questions":[{"question":"Pick tools","multiSelect":true,"options":[{"label":"Go"},{"label":"TS"}]}]}}`)
	m.Update(streamMsg{ok: true, ev: remoteclient.StreamEvent{Event: &domain.Event{
		Seq: 13, SessionID: "s1", Type: domain.EventRequestOpened,
		Request: &domain.Request{ID: "req2", SessionID: "s1", Kind: domain.RequestQuestion, State: domain.RequestPending, Payload: qPayload},
	}}})
	if !strings.Contains(m.View(), "Pick tools") {
		t.Fatalf("question panel not rendered")
	}
	m.Update(keyMsg(" "))
	_, qCmd := m.Update(keyMsg("enter"))
	m.Update(qCmd())
	if len(fb.answers) != 2 || len(fb.answers[1].Answers["Pick tools"]) != 1 {
		t.Fatalf("question answer = %+v", fb.answers)
	}
	m.Update(streamMsg{ok: true, ev: remoteclient.StreamEvent{Event: &domain.Event{
		Seq: 14, SessionID: "s1", Type: domain.EventRequestResolved,
		Request: &domain.Request{ID: "req2", SessionID: "s1", State: domain.RequestResolved},
	}}})

	// Slash commands: /model, /mode, /transport, /help, /copy, /reconnect, /fork, /server, /quit.
	for _, slash := range []string{"/model", "/mode", "/transport", "/help"} {
		m.composer.SetValue(slash)
		m.Update(keyMsg("enter"))
		_ = m.View()
		m.Update(keyMsg("esc"))
	}
	m.composer.SetValue("/transport http")
	_, trCmd := m.Update(keyMsg("enter"))
	m.Update(trCmd())
	if fb.switchedMode != remoteclient.TransportHTTP {
		t.Fatalf("switchedMode = %q, want http", fb.switchedMode)
	}
	m.composer.SetValue("/reconnect")
	_, rcCmd := m.Update(keyMsg("enter"))
	m.Update(rcCmd())
	if fb.reconnected != 1 {
		t.Fatalf("reconnected = %d", fb.reconnected)
	}
	m.composer.SetValue("/copy")
	m.Update(keyMsg("enter"))

	// Autocomplete popup for "/" and "@".
	m.composer.SetValue("/se")
	m.updateAutocomplete()
	if !m.compActive || m.compKind != "/" {
		t.Fatalf("expected slash autocomplete")
	}
	m.Update(keyMsg("tab"))
	if m.compActive {
		t.Fatalf("expected autocomplete to close after tab")
	}
	m.composer.SetValue("check @ma")
	compCmd := m.updateAutocomplete()
	if compCmd != nil {
		m.Update(compCmd())
	}
	if !m.compActive || len(m.compItems) != 1 {
		t.Fatalf("expected @file completion item")
	}

	// Quit closes backend cleanly.
	m.Update(keyMsg("ctrl+q"))
	if !fb.closed {
		t.Fatal("expected backend to be closed on ctrl+q")
	}
}

func TestFirstRunServerSetupForm(t *testing.T) {
	store := &memStore{}
	fb := newFakeBackend()
	m, err := NewModel(Options{Store: store, Dialer: fakeDialer{backend: fb}})
	if err != nil {
		t.Fatal(err)
	}
	if m.screen != screenSetup {
		t.Fatalf("empty config screen = %v, want setup", m.screen)
	}
	if !strings.Contains(m.View(), "Add Remote Server") {
		t.Fatalf("setup view missing title")
	}
	m.setupInputs[0].SetValue("home")
	m.setupInputs[1].SetValue("https://home.example.com")
	m.setupInputs[2].SetValue("secret-tok")
	m.setupInputs[3].SetValue("auto")
	m.setupFocus = len(m.setupInputs) - 1
	_, cmd := m.Update(keyMsg("enter"))
	if cmd == nil || m.screen != screenConnecting {
		t.Fatalf("expected setup save to start connecting, screen=%v err=%s", m.screen, m.setupErr)
	}
	if _, err := store.cfg.GetServer("home"); err != nil {
		t.Fatalf("server not persisted: %v", err)
	}
}

func TestRenderHelpersAndBadges(t *testing.T) {
	st := defaultStyles()
	for _, ts := range []remoteclient.TransportStatus{
		{Active: "webrtc", Route: "direct", RTT: 10 * time.Millisecond, Connected: true},
		{Active: "webrtc", Route: "relay", RTT: 40 * time.Millisecond, Connected: true},
		{Active: "http", Connected: true},
		{Active: "http", Connected: false},
		{Active: "reconnecting"},
		{Active: "connecting"},
		{Active: "disconnected"},
	} {
		if FormatTransportBadge(ts, st) == "" {
			t.Fatalf("empty badge for %+v", ts)
		}
	}
	now := time.Now()
	if FormatRelativeTime(now.Add(-10*time.Second), now) != "just now" {
		t.Fatal("just now failed")
	}
	if FormatRelativeTime(now.Add(-5*time.Minute), now) != "5m ago" {
		t.Fatal("minutes failed")
	}
	if FormatRelativeTime(now.Add(-3*time.Hour), now) != "3h ago" {
		t.Fatal("hours failed")
	}
	if FormatRelativeTime(now.Add(-48*time.Hour), now) != "2d ago" {
		t.Fatal("days failed")
	}

	// Render every item kind + diff + markdown + wrapping.
	exit := 2
	tr := remoteclient.NewTranscript(domain.SessionSnapshot{ID: "s1", Agent: domain.AgentClaude})
	tr.SetAllExpanded(true)
	tr.ApplyInitialPage(remoteclient.HistoryPage{
		Events: []domain.Event{
			{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "p", Kind: domain.ItemPlan, Text: "## Plan\nStep 1"}},
			{Seq: 2, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "d", Kind: domain.ItemDecision, Decision: domain.DecisionApproved, Name: "Bash", Text: "ok"}},
			{Seq: 3, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "e", Kind: domain.ItemError, Text: "boom"}},
			{Seq: 4, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "sub", Kind: domain.ItemSubagent, Name: "explore", Status: domain.ItemPending}},
			{Seq: 5, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "hk", Kind: domain.ItemHook, Name: "Stop", Outcome: domain.HookSuccess}},
			{Seq: 6, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "ctx", Kind: domain.ItemContext, Text: "ctx"}},
			{Seq: 7, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "cmd", Kind: domain.ItemCommand, Status: domain.ItemFailed, ExitCode: &exit, Text: strings.Repeat("line\n", 50)}},
			{Seq: 8, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "stp", Kind: domain.ItemToolCall, Status: domain.ItemStopped}},
			{Seq: 9, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "as", Kind: domain.ItemAssistantMessage, Status: domain.ItemStreaming, Text: strings.Repeat("word ", 40) + "\n```\ncode\n```"}},
		},
	})
	rendered := RenderTranscript(tr, 40, st)
	if !strings.Contains(rendered, "PLAN") || !strings.Contains(rendered, "boom") || !strings.Contains(rendered, "exit code: 2") {
		t.Fatalf("missing rendered item kinds: %s", rendered)
	}
	longDiff := "--- a\n+++ b\n@@ -1 +1 @@\n-old\n+new\n ctx\n" + strings.Repeat("+line\n", 130)
	if !strings.Contains(RenderDiff(longDiff, 80, st), "more diff lines") {
		t.Fatal("expected long diff truncation")
	}
}

func TestModalsServerPickerRequestsAndStartupFlags(t *testing.T) {
	store := &memStore{
		cfg: remoteclient.Config{
			DefaultServer: "home",
			Servers: map[string]remoteclient.ServerProfile{
				"home": {Name: "home", URL: "https://home.example.com", Token: "tok", Transport: remoteclient.TransportAuto, DefaultAgent: domain.AgentCodex},
				"nat":  {Name: "nat", SignalingURL: "https://sig.example.com", Token: "tok", Transport: remoteclient.TransportWebRTC},
			},
		},
		state: remoteclient.LocalState{
			LastServer: "home",
			Servers:    map[string]remoteclient.ServerState{"home": {LastDir: "/home/u/proj", LastSessionID: "s1"}},
		},
	}

	// Startup with --last attaches directly to last session.
	fb := newFakeBackend()
	m, err := NewModel(Options{Store: store, Dialer: fakeDialer{backend: fb}, Last: true})
	if err != nil {
		t.Fatal(err)
	}
	if bm, ok := m.Init()().(tea.BatchMsg); ok && len(bm) > 0 {
		m.Update(bm[0]())
	}
	m.Update(m.attachSessionCmd("s1")())

	// Startup with --new + --dir creates and attaches.
	mNew, err := NewModel(Options{Store: store, Dialer: fakeDialer{backend: fb}, Dir: "/home/u/proj", NewSession: true, TransportOverride: remoteclient.TransportHTTP})
	if err != nil {
		t.Fatal(err)
	}
	if bm, ok := mNew.Init()().(tea.BatchMsg); ok && len(bm) > 0 {
		mNew.Update(bm[0]())
	}
	// Startup with --dir opens Session Picker.
	mDir, err := NewModel(Options{Store: store, Dialer: fakeDialer{backend: fb}, Dir: "/home/u/proj"})
	if err != nil {
		t.Fatal(err)
	}
	if bm, ok := mDir.Init()().(tea.BatchMsg); ok && len(bm) > 0 {
		mDir.Update(bm[0]())
	}
	if mDir.screen != screenSessions {
		t.Fatalf("dir flag screen = %v, want sessions", mDir.screen)
	}

	// Exercise Server Picker: open via /server, navigate, add, delete, connect.
	m.composer.SetValue("/server")
	m.Update(keyMsg("enter"))
	if m.screen != screenServers {
		t.Fatalf("expected screenServers")
	}
	_ = m.View()
	m.Update(keyMsg("down"))
	m.Update(keyMsg("up"))
	m.Update(keyMsg("a")) // open setup form
	m.Update(keyMsg("tab"))
	m.Update(keyMsg("esc")) // back to servers
	m.Update(keyMsg("d"))   // delete server
	m.Update(keyMsg("esc")) // return to chat

	// Exercise Folder Picker: /folder, navigate into parent and subfolder, open current dir with 'o', type path with 'g'.
	m.composer.SetValue("/folder")
	m.Update(keyMsg("enter"))
	m.Update(m.loadFoldersCmd("")())
	m.Update(keyMsg("down"))
	m.Update(keyMsg("down"))
	m.Update(keyMsg("enter")) // descend
	m.Update(keyMsg("g"))
	m.pathInput.SetValue("/home/u/proj")
	m.Update(keyMsg("enter"))
	m.Update(keyMsg("o")) // open current dir -> sessions

	// Session Picker: filter, toggle archived, create new session via modal.
	m.Update(keyMsg("/"))
	m.filterInput.SetValue("auth")
	m.Update(keyMsg("enter"))
	m.Update(keyMsg("a"))
	m.Update(keyMsg("n"))
	m.Update(m.loadModelsCmd(domain.AgentClaude, "/home/u/proj")())
	m.Update(keyMsg("left"))
	m.Update(keyMsg("down"))
	m.Update(keyMsg("right"))
	m.Update(keyMsg("down"))
	m.Update(keyMsg("right"))
	m.Update(keyMsg("down"))
	m.Update(keyMsg("right"))
	_, createCmd := m.Update(keyMsg("enter"))
	m.Update(createCmd())
	if m.screen != screenChat {
		t.Fatalf("expected screenChat after create session")
	}

	// Modals: /model apply, /mode apply, /transport [1/2/3/r], /fork, /expand, /collapse, Ctrl+P.
	m.composer.SetValue("/model")
	m.Update(keyMsg("enter"))
	m.Update(m.loadModelsCmd(domain.AgentClaude, "/home/u/proj")())
	m.Update(keyMsg("down"))
	m.Update(keyMsg("right"))
	_, modCmd := m.Update(keyMsg("enter"))
	m.Update(modCmd())

	m.composer.SetValue("/mode")
	m.Update(keyMsg("enter"))
	m.Update(keyMsg("down"))
	_, modeCmd := m.Update(keyMsg("enter"))
	m.Update(modeCmd())

	for _, k := range []string{"1", "2", "3", "r"} {
		m.composer.SetValue("/transport")
		m.Update(keyMsg("enter"))
		_, tc := m.Update(keyMsg(k))
		if tc != nil {
			m.Update(tc())
		}
	}

	m.composer.SetValue("/fork")
	_, fkCmd := m.Update(keyMsg("enter"))
	m.Update(fkCmd())
	m.composer.SetValue("/expand")
	m.Update(keyMsg("enter"))
	m.composer.SetValue("/collapse")
	m.Update(keyMsg("enter"))

	// RequestPanel edge cases: permission deny with message, single-select question Other, elicitation JSON & decline.
	rp := newRequestPanel()
	rp.Sync([]domain.Request{{ID: "p1", Kind: domain.RequestPermission, State: domain.RequestPending, Title: "Bash"}})
	rp.Update(keyMsg("r"))
	rp.input.SetValue("not safe")
	ans, done, _ := rp.Update(keyMsg("enter"))
	if !done || ans.Allow || ans.Message != "not safe" {
		t.Fatalf("deny reason = %+v done=%v", ans, done)
	}
	rp.Sync([]domain.Request{{ID: "p2", Kind: domain.RequestPermission, State: domain.RequestPending}})
	if ans, done, _ := rp.Update(keyMsg("a")); !done || !ans.Allow {
		t.Fatalf("allow = %+v %v", ans, done)
	}
	rp.Sync([]domain.Request{{ID: "p3", Kind: domain.RequestPermission, State: domain.RequestPending}})
	if ans, done, _ := rp.Update(keyMsg("d")); !done || ans.Allow {
		t.Fatalf("deny = %+v %v", ans, done)
	}

	// Single-select question with Other custom answer.
	q2 := json.RawMessage(`{"questions":[{"question":"Env?","options":[{"label":"Dev","description":"local"}]}]}`)
	rp.Sync([]domain.Request{{ID: "q2", Kind: domain.RequestQuestion, State: domain.RequestPending, Payload: q2}})
	_ = rp.View(80, 20, defaultStyles())
	rp.Update(keyMsg("down")) // move to Other
	rp.Update(keyMsg("enter"))
	rp.input.SetValue("Staging")
	if ans, done, _ := rp.Update(keyMsg("enter")); !done || ans.Answers["Env?"][0] != "Staging" {
		t.Fatalf("other answer = %+v %v", ans, done)
	}

	// Elicitation submit + decline.
	rp.Sync([]domain.Request{{ID: "e1", Kind: domain.RequestElicitation, State: domain.RequestPending, Title: "API key"}})
	_ = rp.View(80, 20, defaultStyles())
	rp.input.SetValue(`{"key":"val"}`)
	if ans, done, _ := rp.Update(keyMsg("enter")); !done || !ans.Allow || string(ans.Content) != `{"key":"val"}` {
		t.Fatalf("elicitation json = %+v %v", ans, done)
	}
	rp.Sync([]domain.Request{{ID: "e2", Kind: domain.RequestElicitation, State: domain.RequestPending}})
	if ans, done, _ := rp.Update(keyMsg("esc")); !done || ans.Allow {
		t.Fatalf("elicitation decline = %+v %v", ans, done)
	}

	// Stream resync path, Ctrl+P switcher, PgDn follow, connectedMsg error, and setup token_file path.
	_, resyncCmd := m.Update(streamMsg{ok: true, ev: remoteclient.StreamEvent{ResyncRequired: true}})
	if resyncCmd != nil {
		m.Update(resyncedMsg{events: []domain.Event{{Seq: 99, SessionID: m.transcript.Session.ID, Type: domain.EventTurnEnded}}})
	}
	m.Update(keyMsg("pgdown"))
	m.Update(keyMsg("ctrl+p"))
	if m.modal != modalPalette {
		t.Fatalf("ctrl+p modal = %v, want modalPalette", m.modal)
	}
	m.Update(keyMsg("enter")) // first palette action switches to sessions
	if m.screen != screenSessions {
		t.Fatalf("palette session switch screen = %v, want sessions", m.screen)
	}
	m.Update(keyMsg("s"))
	m.Update(keyMsg("enter")) // reconnect from server picker
	m.Update(keyMsg("esc"))   // cancel connecting -> servers
	m.Update(connectedMsg{profile: remoteclient.ServerProfile{Name: "home"}, err: context.DeadlineExceeded})
	if m.screen != screenServers || m.errMsg == "" {
		t.Fatalf("expected server picker with error on failed connect")
	}
	m.Update(keyMsg("a"))
	m.Update(keyMsg("down"))
	m.Update(keyMsg("up"))
	m.setupInputs[0].SetValue("local")
	m.setupInputs[1].SetValue("http://127.0.0.1:7777")
	m.setupInputs[2].SetValue("~/.dsx/token")
	m.setupInputs[3].SetValue("http")
	m.setupFocus = len(m.setupInputs) - 1
	m.Update(keyMsg("enter"))
	if p, err := store.cfg.GetServer("local"); err != nil || p.TokenFile != "~/.dsx/token" {
		t.Fatalf("expected token_file saved: %+v %v", p, err)
	}
}

func TestLargeSessionAndFolderListsFitTerminalHeight(t *testing.T) {
	store := &memStore{
		cfg: remoteclient.Config{
			DefaultServer: "home",
			Servers: map[string]remoteclient.ServerProfile{
				"home": {Name: "home", URL: "https://home.example.com", Token: "tok", Transport: remoteclient.TransportHTTP},
			},
		},
	}
	fb := newFakeBackend()
	now := time.Now()
	fb.sessions = make([]domain.SessionSnapshot, 0, 450)
	for i := range 450 {
		fb.sessions = append(fb.sessions, domain.SessionSnapshot{
			ID:       domain.SessionID("sess-" + string(rune('a'+i%26)) + "-" + time.Duration(i).String()),
			Agent:    domain.AgentClaude,
			Cwd:      "/home/u/ai-harness",
			Title:    "Session #" + strings.Repeat("0", 0) + formatInt(i),
			Status:   domain.StatusIdle,
			ActiveAt: now.Add(-time.Duration(i) * time.Minute),
		})
	}

	m, err := NewModel(Options{Store: store, Dialer: fakeDialer{backend: fb}, Dir: "/home/u/ai-harness"})
	if err != nil {
		t.Fatal(err)
	}
	const termHeight = 30
	m.Update(tea.WindowSizeMsg{Width: 100, Height: termHeight})
	if bm, ok := m.Init()().(tea.BatchMsg); ok && len(bm) > 0 {
		m.Update(bm[0]())
	}
	m.Update(m.loadSessionsCmd()())

	view := m.View()
	lines := strings.Split(view, "\n")
	if len(lines) > termHeight {
		t.Fatalf("session picker rendered %d lines, exceeds terminal height %d", len(lines), termHeight)
	}
	if !strings.Contains(view, "home") || !strings.Contains(view, "+ New session") || !strings.Contains(view, "▸ ") {
		t.Fatalf("session picker top/cursor clipped off-screen:\n%s", view)
	}

	// Page down deep into the 450-session list and confirm cursor stays visible and height stays bounded.
	for range 4 {
		m.Update(keyMsg("pgdown"))
	}
	scrolled := m.View()
	if got := len(strings.Split(scrolled, "\n")); got > termHeight {
		t.Fatalf("scrolled session picker rendered %d lines, exceeds %d", got, termHeight)
	}
	if !strings.Contains(scrolled, "▸ ") || !strings.Contains(scrolled, "home") {
		t.Fatalf("scrolled session picker lost cursor or header:\n%s", scrolled)
	}
	if m.sessionCursor <= 10 {
		t.Fatalf("expected pgdown to advance sessionCursor significantly, got %d", m.sessionCursor)
	}

	// Folder picker with 100 folders must also fit within termHeight and keep cursor visible when scrolling.
	m.screen = screenFolders
	m.folderListing.Path = "/home/u"
	m.folderListing.Parent = "/home"
	m.folderListing.Folders = make([]app.Folder, 0, 100)
	for i := range 100 {
		m.folderListing.Folders = append(m.folderListing.Folders, app.Folder{
			Name: "dir-" + formatInt(i),
			Path: "/home/u/dir-" + formatInt(i),
		})
	}
	m.recentFolders = make([]remoteclient.RecentFolder, 0, 25)
	for i := range 25 {
		m.recentFolders = append(m.recentFolders, remoteclient.RecentFolder{
			Path:         "/home/u/recent-" + formatInt(i),
			SessionCount: i + 1,
		})
	}
	m.folderCursor = 0
	for range 5 {
		m.Update(keyMsg("pgdown"))
	}
	fView := m.View()
	if got := len(strings.Split(fView, "\n")); got > termHeight {
		t.Fatalf("folder picker rendered %d lines, exceeds %d", got, termHeight)
	}
	if !strings.Contains(fView, "▸ ") || !strings.Contains(fView, "home") {
		t.Fatalf("folder picker lost cursor or header:\n%s", fView)
	}
}

func formatInt(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func TestRenderTranscriptHidesBlankAssistantAndGroupsToolRuns(t *testing.T) {
	tr := remoteclient.NewTranscript(domain.SessionSnapshot{ID: "s1", Agent: domain.AgentNative})
	evs := []domain.Event{
		{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "u1", SessionID: "s1", Kind: domain.ItemUserMessage, Text: "Build plan"}},
	}
	seq := domain.Seq(2)
	for i := range 20 {
		evs = append(evs,
			domain.Event{Seq: seq, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: domain.ItemID("empty-" + formatInt(i)), SessionID: "s1", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: ""}},
		)
		seq++
		status := domain.ItemCompleted
		code := 0
		if i == 19 {
			status = domain.ItemFailed
			code = 1
		}
		evs = append(evs,
			domain.Event{Seq: seq, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{
				ID: domain.ItemID("cmd-" + formatInt(i)), SessionID: "s1", TurnID: "t1",
				Kind: domain.ItemCommand, Name: "bash", Status: status, ExitCode: &code,
				Input: json.RawMessage(`{"command":"git status"}`), Text: "out",
			}},
		)
		seq++
	}
	evs = append(evs,
		domain.Event{Seq: seq, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a-final", SessionID: "s1", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "All done."}},
	)
	tr.ApplyInitialPage(remoteclient.HistoryPage{Events: evs})

	collapsed := RenderTranscript(tr, 80, defaultStyles())
	if strings.Count(collapsed, "ASSISTANT") != 1 {
		t.Fatalf("expected exactly 1 ASSISTANT header (blank ones hidden), got %d:\n%s", strings.Count(collapsed, "ASSISTANT"), collapsed)
	}
	if !strings.Contains(collapsed, "Ran 20 commands") || !strings.Contains(collapsed, "1 failed") {
		t.Fatalf("expected grouped command summary, got:\n%s", collapsed)
	}
	if lineCount := len(strings.Split(collapsed, "\n")); lineCount > 15 {
		t.Fatalf("collapsed transcript too tall (%d lines), expected <= 15:\n%s", lineCount, collapsed)
	}

	// Expanding (Ctrl+O) reveals individual commands.
	tr.SetAllExpanded(true)
	expanded := RenderTranscript(tr, 80, defaultStyles())
	if !strings.Contains(expanded, "git status") || strings.Count(expanded, "bash") < 20 {
		t.Fatalf("expanded transcript should show all 20 bash commands:\n%s", expanded)
	}

	// Grouping summary covers read/search/web/custom tools and hides silent hooks.
	tr2 := remoteclient.NewTranscript(domain.SessionSnapshot{ID: "s2", Agent: domain.AgentClaude, Status: domain.StatusRunning})
	tr2.ApplyInitialPage(remoteclient.HistoryPage{
		Events: []domain.Event{
			{Seq: 1, SessionID: "s2", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "h1", Kind: domain.ItemHook, Name: "PreToolUse", Outcome: domain.HookSuccess}},
			{Seq: 2, SessionID: "s2", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "t1", Kind: domain.ItemToolCall, Name: "Read", Status: domain.ItemCompleted, Input: json.RawMessage(`{"file_path":"a.go"}`)}},
			{Seq: 3, SessionID: "s2", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "t2", Kind: domain.ItemToolCall, Name: "Grep", Status: domain.ItemCompleted}},
			{Seq: 4, SessionID: "s2", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "t3", Kind: domain.ItemToolCall, Name: "WebFetch", Status: domain.ItemCompleted}},
			{Seq: 5, SessionID: "s2", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "t4", Kind: domain.ItemToolCall, Name: "WebSearch", Status: domain.ItemCompleted}},
			{Seq: 6, SessionID: "s2", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "t5", Kind: domain.ItemToolCall, Name: "send_agent", Status: domain.ItemCompleted}},
			{Seq: 7, SessionID: "s2", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "t6", Kind: domain.ItemToolCall, Name: "send_agent", Status: domain.ItemCompleted}},
		},
	})
	sumView := RenderTranscript(tr2, 80, defaultStyles())
	if strings.Contains(sumView, "PreToolUse") || !strings.Contains(sumView, "Read 1 file") || !strings.Contains(sumView, "send_agent ×2") || !strings.Contains(sumView, "Agent is working") {
		t.Fatalf("unexpected grouped summary view:\n%s", sumView)
	}
}

func TestAttachErrorStaysOnSessionsAndAutoLoadsPastCollapsedGroup(t *testing.T) {
	store := &memStore{
		cfg: remoteclient.Config{
			DefaultServer: "home",
			Servers: map[string]remoteclient.ServerProfile{
				"home": {Name: "home", URL: "https://home.example.com", Token: "tok", Transport: remoteclient.TransportHTTP},
			},
		},
	}
	fb := newFakeBackend()
	m, err := NewModel(Options{Store: store, Dialer: fakeDialer{backend: fb}, Dir: "/home/u/proj"})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})
	if bm, ok := m.Init()().(tea.BatchMsg); ok && len(bm) > 0 {
		m.Update(bm[0]())
	}

	// Failed attach stays on screenSessions instead of kicking back to screenFolders.
	m.Update(sessionAttachedMsg{err: context.DeadlineExceeded})
	if m.screen != screenSessions || !strings.Contains(m.errMsg, "deadline exceeded") {
		t.Fatalf("expected to stay on screenSessions with error, got screen=%v err=%q", m.screen, m.errMsg)
	}

	// Attaching a page with only a collapsed tool burst + HasMore triggers automatic older-page load.
	evs := make([]domain.Event, 0, 10)
	for i := range 10 {
		code := 0
		evs = append(evs, domain.Event{
			Seq: domain.Seq(100 + i), SessionID: "s1", Type: domain.EventItemUpdated,
			Item: &domain.Item{ID: domain.ItemID("c" + formatInt(i)), SessionID: "s1", TurnID: "t1", Kind: domain.ItemCommand, Name: "bash", Status: domain.ItemCompleted, ExitCode: &code},
		})
	}
	_, cmd := m.Update(sessionAttachedMsg{
		session: domain.SessionSnapshot{ID: "s1", Agent: domain.AgentNative, Cwd: "/home/u/proj"},
		page:    remoteclient.HistoryPage{Events: evs, HasMore: true},
	})
	if cmd == nil {
		t.Fatal("expected automatic older-history load cmd when collapsed group does not fill viewport")
	}
}

func TestUXUpgradesMarkdownCyrillicMousePaletteSidebarDiff(t *testing.T) {
	st := defaultStyles()

	// 1. Cyrillic visual wrapping & padding (must NOT wrap at half width!).
	cyr := "Верхнеуровневый план декомпозиции SuperApp и архитектуры"
	wrapped := wrapVisual(cyr, 60)
	if strings.Contains(wrapped, "\n") {
		t.Fatalf("Cyrillic line (56 visual cols) wrapped prematurely at width 60:\n%s", wrapped)
	}
	padded := padRight("Верхнеуровневый план", 24)
	if w := len([]rune(padded)); w != 24 {
		t.Fatalf("padRight Cyrillic runes = %d, want 24 (%q)", w, padded)
	}

	// 2. Rich Markdown: headings, inline styles, lists, blockquote, rule, table, highlighted Go code.
	md := "# Заголовок\n\n## Секция\n\n### Подсекция\n\nТекст с **жирным**, *курсивом*, `кодом` и [ссылкой](https://example.com).\n\n> Цитата\n\n---\n\n- Пункт 1\n1. Шаг один\n\n| Поле | Значение |\n|---|---|\n| Сервер | home |\n\n```go\npackage main\nfunc main() {}\n```"
	rendered := RenderMarkdown(md, 70, st)
	for _, want := range []string{"Заголовок", "Секция", "Подсекция", "• Пункт 1", "1. Шаг один", "┌", "Сервер", "package"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("RenderMarkdown missing %q:\n%s", want, rendered)
		}
	}

	// 3. Full model test on wide terminal (sidebar ON, mouse scroll, palette, diff inspector, block focus, prompt history, folder filter).
	store := &memStore{
		cfg: remoteclient.Config{
			DefaultServer: "home",
			Servers: map[string]remoteclient.ServerProfile{
				"home": {Name: "home", URL: "https://home.example.com", Token: "tok", Transport: remoteclient.TransportHTTP},
			},
		},
	}
	fb := newFakeBackend()
	m, err := NewModel(Options{Store: store, Dialer: fakeDialer{backend: fb}, SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 132, Height: 36})
	if bm, ok := m.Init()().(tea.BatchMsg); ok && len(bm) > 0 {
		m.Update(bm[0]())
	}
	m.Update(m.attachSessionCmd("s1")())

	// Populate Goal, Todos, Usage to verify Context Sidebar renders them.
	m.transcript.Apply(domain.Event{Seq: 50, SessionID: "s1", Type: domain.EventGoal, Goal: &domain.Goal{Objective: "Ship TUI v2", Status: domain.GoalActive}})
	m.transcript.Apply(domain.Event{Seq: 51, SessionID: "s1", Type: domain.EventTodo, Todos: []domain.TodoItem{{Content: "Markdown", Status: "completed"}, {Content: "Sidebar", Status: "in_progress"}}})
	m.transcript.Apply(domain.Event{Seq: 52, SessionID: "s1", Type: domain.EventUsage, Usage: &domain.Usage{InputTokens: 12500, OutputTokens: 3200}})
	wideView := m.View()
	for _, want := range []string{"GOAL", "TODOS", "FILES", "Ship TUI v2"} {
		if !strings.Contains(wideView, want) {
			t.Fatalf("wide chat view missing sidebar section %q:\n%s", want, wideView)
		}
	}

	// Toggle sidebar off & back on via Ctrl+B.
	m.Update(keyMsg("ctrl+b"))
	if m.showSidebar() {
		t.Fatal("expected sidebar hidden after Ctrl+B")
	}
	m.Update(keyMsg("ctrl+b"))

	// Prompt history (send -> up arrow recalls -> down arrow restores).
	m.composer.SetValue("first prompt")
	_, sendCmd := m.Update(keyMsg("enter"))
	if sendCmd != nil {
		m.Update(sendCmd())
	}
	m.Update(keyMsg("up"))
	if m.composer.Value() != "first prompt" {
		t.Fatalf("up arrow did not recall prompt history: %q", m.composer.Value())
	}
	m.Update(keyMsg("down"))
	if m.composer.Value() != "" {
		t.Fatalf("down arrow did not restore draft: %q", m.composer.Value())
	}

	// Single tool block focus (Ctrl+T -> step -> Enter toggle -> Esc exit).
	m.Update(keyMsg("ctrl+t"))
	if !m.blockFocusMode || m.focusedBlockID == "" {
		t.Fatal("expected blockFocusMode active")
	}
	m.Update(keyMsg("up"))
	m.Update(keyMsg("down"))
	m.Update(keyMsg("enter"))
	_ = m.View()
	m.Update(keyMsg("esc"))
	if m.blockFocusMode {
		t.Fatal("expected blockFocusMode cleared on Esc")
	}

	// Diff Inspector (Ctrl+G -> render -> n/p/pgdn/pgup/mouse wheel -> Esc).
	m.Update(keyMsg("ctrl+g"))
	if m.modal != modalDiff || !strings.Contains(m.View(), "Session Diff Inspector") {
		t.Fatalf("expected Diff Inspector modal")
	}
	m.Update(keyMsg("n"))
	m.Update(keyMsg("p"))
	m.Update(keyMsg("pgdown"))
	m.Update(keyMsg("pgup"))
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp})
	m.Update(keyMsg("esc"))

	// Command Palette (Ctrl+P -> filter -> mouse wheel -> execute /mouse -> toast expire).
	m.Update(keyMsg("ctrl+p"))
	if m.modal != modalPalette || !strings.Contains(m.View(), "Command Palette") {
		t.Fatalf("expected Command Palette modal")
	}
	m.paletteInput.SetValue("mouse")
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp})
	m.Update(keyMsg("enter"))
	if m.mouseEnabled {
		t.Fatal("expected /mouse palette action to disable mouse capture")
	}
	m.Update(toastExpireMsg{id: m.toastID})
	if m.notice != "" {
		t.Fatal("expected toast to expire")
	}

	// Mouse wheel scrolling on chat, sessions, folders, servers, and model modal.
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp})
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	m.composer.SetValue("/model")
	m.Update(keyMsg("enter"))
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp})
	m.Update(keyMsg("esc"))

	// Folder picker instant filter + mouse wheel + Esc returning back to chat!
	m.composer.SetValue("/folder")
	m.Update(keyMsg("enter"))
	m.Update(m.loadFoldersCmd("")())
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown})
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelUp})
	m.Update(keyMsg("/"))
	m.folderFilter.SetValue("proj")
	_ = m.View()
	m.Update(keyMsg("esc"))
	m.Update(keyMsg("esc"))
	if m.screen != screenChat {
		t.Fatalf("Esc in folder picker should return to active chat, got %v", m.screen)
	}

	// Quota bar thresholds and token formatting.
	if compactTokens(500) != "500" || compactTokens(1_500_000) != "1.5M" {
		t.Fatal("compactTokens mismatch")
	}
	for _, pct := range []int{0, 40, 70, 95, 120} {
		if renderQuotaBar(pct, 10, st) == "" {
			t.Fatalf("empty quota bar for %d", pct)
		}
	}
}

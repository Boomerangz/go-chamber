package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// ManagerConfig wires the manager's dependencies.
type ManagerConfig struct {
	// Transcripts writes persistent handoff files for forks to another agent.
	Transcripts  TranscriptFiles
	ChatFolders  ChatFolders
	ChatDefaults ChatDefaultsRepo
	Repo         SessionRepo
	Runtimes     RuntimeFactory
	Bus          EventBus
	// Accounts optionally reports and starts agent logins.
	Accounts AccountManager
	// Quotas optionally caches quota snapshots; QuotaProvider fetches them.
	Quotas        QuotaRepo
	QuotaProvider QuotaProvider
	// NewID generates session, turn and item ids. Defaults to random hex.
	NewID func() string
	// Now stamps session creation and activity. Defaults to time.Now.
	Now func() time.Time
	// Models optionally lists the models each agent offers.
	Models ModelCatalog
	// History optionally replays the event log; Restore uses it to close
	// requests a previous process left open.
	History EventHistory
	// NativeGoals restores the durable goal from a Native conversation.
	NativeGoals NativeGoalReader
	NativeJobs  NativeJobKiller
	// IdleTimeout closes a Claude process idle this long; the session becomes
	// detached and resumes on the next message. Zero keeps processes alive.
	IdleTimeout time.Duration
	// CodexIdleTimeout unloads idle Codex threads; zero disables unloading.
	CodexIdleTimeout time.Duration
	// Eraser optionally removes deleted sessions' records.
	Eraser SessionEraser
	// Folders optionally checks a new session's folder exists.
	Folders FolderProbe
	// CLIs optionally tells whether each agent's CLI is installed; without
	// it every CLI is assumed to be.
	CLIs CLIFinder
	// Terminals optionally lets go of a deleted session's shells.
	Terminals ShellUnbinder
	// Titlers optionally name sessions of agents that do not name their own,
	// after the first turn.
	Titlers map[domain.AgentKind]Titler
	// Logf optionally receives failures nobody waits on, like a name that could not be generated.
	Logf func(format string, args ...any)
	// Presets resolves and validates Native agent presets when configured.
	Presets PresetResolver
	// CopyNativeOverrides optionally copies per-session Native overrides when
	// forking a Native session or spawning a Native subagent.
	CopyNativeOverrides func(ctx context.Context, from, to domain.SessionID) error
	// DeleteNativeOverrides optionally cleans up per-session Native overrides on discard.
	DeleteNativeOverrides func(ctx context.Context, id domain.SessionID) error
}

// ShellUnbinder forgets the sessions shells were opened for.
type ShellUnbinder interface {
	Unbind(ids ...domain.SessionID)
}

// FolderProbe tells whether a folder exists.
type FolderProbe interface {
	FolderExists(path string) (bool, error)
}

// checkFolder refuses a folder that is gone, so no agent is started where
// it never could; missing names the refusal.
func (m *Manager) checkFolder(path string, missing func(string) error) error {
	if m.cfg.Folders == nil {
		return nil
	}
	ok, err := m.cfg.Folders.FolderExists(path)
	switch {
	case err != nil:
		return err
	case !ok:
		return missing(path)
	}
	return nil
}

// markGoneFolders sets FolderGone on sessions whose folder is not there,
// looking at each folder once. A folder that can't be looked at isn't
// called gone; a removed worktree is marked as such already.
func (m *Manager) markGoneFolders(snaps []domain.SessionSnapshot) {
	if m.cfg.Folders == nil {
		return
	}
	gone := map[string]bool{}
	for i := range snaps {
		s := &snaps[i]
		if s.Worktree != nil && s.Worktree.Removed {
			continue
		}
		g, seen := gone[s.Cwd]
		if !seen {
			ok, err := m.cfg.Folders.FolderExists(s.Cwd)
			g = err == nil && !ok
			gone[s.Cwd] = g
		}
		s.FolderGone = g
	}
}

// EventHistory replays a session's published events.
type EventHistory interface {
	History(session domain.SessionID, since domain.Seq) []domain.Event
	// Requests returns only the request opened/resolved events.
	Requests(session domain.SessionID) []domain.Event
}

// ErrNoRuntime says no agent runs for the session, so there is nothing to
// stop: callers that only want it stopped may take it as done.
var ErrNoRuntime = errors.New("no agent is running for the session")

// ErrManagerClosed refuses to start an agent once the manager is closed.
var ErrManagerClosed = errors.New("server is shutting down")

// Manager is the session use-case boundary: it owns the in-memory registry
// of sessions, lazily attaches agent runtimes and turns runtime events into
// the normalized, sequenced event log.
type Manager struct {
	chatMu        sync.Mutex // Serializes chat folder ownership changes.
	cfg           ManagerConfig
	refs          SessionReferenceResolver
	modelSettings NativeModelResolver

	mu            sync.Mutex
	agyOperations sync.Map
	// saveMu orders session saves (see save); it is never taken under mu.
	saveMu  sync.Mutex
	quotaMu sync.Mutex
	// quotaEventsMu keeps runtime quota publication in cache update order.
	quotaEventsMu sync.Mutex
	sessions      map[domain.SessionID]*domain.Session
	runtimes      map[domain.SessionID]AgentRuntime
	pending       map[domain.SessionID]map[domain.RequestID]*domain.Request
	// restart marks sessions whose runtime must be replaced before the next
	// turn (a model change it couldn't apply live).
	restart map[domain.SessionID]bool
	// quotaCut marks sessions a limit interrupted while the agent's turn
	// still winds down; a turn started before it ends needs a fresh agent.
	quotaCut map[domain.SessionID]bool
	// idle holds timers that retire idle Claude processes and Codex threads.
	idle map[domain.SessionID]*idleTimer
	// resume holds the timers that continue quota-interrupted sessions.
	resume map[domain.SessionID]*time.Timer
	// stopping marks sessions whose owner asked to stop the running turn.
	stopping map[domain.SessionID]bool
	// reviewOwners reserves the implementation and reviewer while their turns alternate.
	reviewOwners map[domain.SessionID]domain.SessionID
	// titleSeed holds the first message of a session awaiting its generated name.
	titleSeed map[domain.SessionID]string
	// answering holds a session's runtime events while an answer goes out and
	// its decision is recorded, so what the agent says back comes after it.
	answering map[domain.SessionID]*sync.Mutex
	// deleted marks sessions being (or already) deleted, so a late caller
	// does not load the record back before it is erased.
	deleted     map[domain.SessionID]bool
	reservedIDs map[domain.SessionID]bool
	// turnResults stores the most recent completed turn outcome per session for
	// race-free ChildAgents.Wait; turnWaiters holds channels waiting on the turn.
	turnResults map[domain.SessionID]domain.TurnResult
	turnWaiters map[domain.SessionID][]chan domain.TurnResult
	// closed is set by Close: no agent starts after it.
	closed bool
}

func NewManager(cfg ManagerConfig) *Manager {
	if cfg.NewID == nil {
		cfg.NewID = randomID
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Manager{
		cfg:          cfg,
		sessions:     map[domain.SessionID]*domain.Session{},
		runtimes:     map[domain.SessionID]AgentRuntime{},
		pending:      map[domain.SessionID]map[domain.RequestID]*domain.Request{},
		restart:      map[domain.SessionID]bool{},
		quotaCut:     map[domain.SessionID]bool{},
		idle:         map[domain.SessionID]*idleTimer{},
		resume:       map[domain.SessionID]*time.Timer{},
		stopping:     map[domain.SessionID]bool{},
		reviewOwners: map[domain.SessionID]domain.SessionID{},
		titleSeed:    map[domain.SessionID]string{},
		answering:    map[domain.SessionID]*sync.Mutex{},
		deleted:      map[domain.SessionID]bool{},
		reservedIDs:  map[domain.SessionID]bool{},
	}
}

// RandomID returns a 128-bit random hex identifier.
func RandomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomID() string { return RandomID() }

// WithNativeModelSettings attaches the Native model profile/defaults resolver.
func (m *Manager) WithNativeModelSettings(s NativeModelResolver) *Manager {
	m.modelSettings = s
	return m
}

// NewSessionID generates a new session identifier using the manager's configured generator.
func (m *Manager) NewSessionID() domain.SessionID { return domain.SessionID(m.cfg.NewID()) }

// RegisterSession persists and announces a newly constructed domain session.
func (m *Manager) RegisterSession(ctx context.Context, s *domain.Session) (domain.SessionSnapshot, error) {
	return m.registerSession(ctx, s)
}

// PublishEvent forwards an event to the manager's configured event bus when present.
func (m *Manager) PublishEvent(ev domain.Event) {
	if m.cfg.Bus != nil {
		m.cfg.Bus.Publish(ev)
	}
}

// EventHistory returns the manager's configured event history reader, if any.
func (m *Manager) EventHistory() EventHistory { return m.cfg.History }

// LoadChatDefaults returns the saved chat defaults when a defaults repo is configured.
func (m *Manager) LoadChatDefaults(ctx context.Context) (ChatDefaults, bool, error) {
	if m.cfg.ChatDefaults == nil {
		return ChatDefaults{}, false, nil
	}
	defaults, err := m.cfg.ChatDefaults.LoadChatDefaults(ctx)
	return defaults, err == nil, err
}

// MultiRunMembershipChanged notifies subscribers that a session's multi-run membership changed.
func (m *Manager) MultiRunMembershipChanged(id domain.SessionID) {
	m.PublishEvent(domain.Event{SessionID: id, Type: domain.EventMultiRunMembership})
}

// Logf writes a diagnostic message to the manager's configured logger when present.
func (m *Manager) Logf(format string, args ...any) {
	if m.cfg.Logf != nil {
		m.cfg.Logf(format, args...)
	}
}

// CreateSession registers a new detached session and persists it.
func (m *Manager) CreateSession(ctx context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error) {
	return m.CreateSessionWithPreset(ctx, agent, cwd, "")
}

// CreateSessionWithPreset creates a session and, for Native, attaches a
// validated preset. An unknown preset fails before the session exists.
func (m *Manager) CreateSessionWithPreset(ctx context.Context, agent domain.AgentKind, cwd, presetID string) (domain.SessionSnapshot, error) {
	presetID = strings.TrimSpace(presetID)
	if presetID != "" {
		if agent != domain.AgentNative {
			return domain.SessionSnapshot{}, fmt.Errorf("%w: presets apply only to Native sessions", ErrPresetUnsupported)
		}
		if m.cfg.Presets == nil {
			return domain.SessionSnapshot{}, fmt.Errorf("%w: %s", ErrPresetNotFound, presetID)
		}
		if _, err := m.cfg.Presets.ResolveAt(ctx, cwd, presetID); err != nil {
			return domain.SessionSnapshot{}, err
		}
	}
	id := domain.SessionID(m.cfg.NewID())
	s, err := domain.NewSession(id, agent, cwd)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if presetID != "" {
		if err := s.SetPreset(presetID); err != nil {
			return domain.SessionSnapshot{}, err
		}
	}
	if agent == domain.AgentNative && m.modelSettings != nil {
		if resolved, rerr := m.modelSettings.ResolveForNewSession(ctx, cwd, false, ResolvedNativeChoice{}, ""); rerr == nil {
			if resolved.Model != "" {
				_ = s.SetModel(resolved.Model, resolved.Effort)
			}
			if resolved.StepLimit > 0 {
				_ = s.SetStepLimit(resolved.StepLimit)
			}
		}
	}
	return m.registerSession(ctx, s)
}

// SetPreset changes a Native session's preset. The active runtime is retired
// when idle; when a turn or background work is active, the new preset applies
// from the next turn.
func (m *Manager) SetPreset(ctx context.Context, id domain.SessionID, presetID string) (domain.SessionSnapshot, error) {
	s, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	presetID = strings.TrimSpace(presetID)
	if s.Agent() != domain.AgentNative {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: session agent is %s", ErrPresetUnsupported, s.Agent())
	}
	m.mu.Lock()
	snapshot := s.Snapshot()
	m.mu.Unlock()
	if presetID != "" {
		if m.cfg.Presets == nil {
			return domain.SessionSnapshot{}, fmt.Errorf("%w: %s", ErrPresetNotFound, presetID)
		}
		if _, err := m.cfg.Presets.ResolveFor(ctx, snapshot, presetID); err != nil {
			return domain.SessionSnapshot{}, err
		}
	}
	old := snapshot.Preset
	m.mu.Lock()
	if err = s.SetPreset(presetID); err != nil {
		m.mu.Unlock()
		return domain.SessionSnapshot{}, err
	}
	rt := m.runtimes[id]
	var stale []*domain.Request
	if rt != nil {
		if s.Status() == domain.StatusRunning || s.Snapshot().BackgroundTasks > 0 {
			m.restart[id] = true
		} else {
			stale = m.retire(s)
		}
	}
	m.mu.Unlock()
	m.publishStale(id, stale)
	snap, err := m.announce(ctx, s)
	if err != nil {
		m.mu.Lock()
		_ = s.SetPreset(old)
		m.mu.Unlock()
		return domain.SessionSnapshot{}, err
	}
	return snap, nil
}

// ReloadNativeRuntime schedules a clean runtime refresh before the next turn
// so updated Native settings, skills, or hooks take effect without disrupting
// idle or running sessions. When id is empty, all active Native runtimes are
// marked for refresh.
func (m *Manager) ReloadNativeRuntime(id domain.SessionID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	mark := func(sid domain.SessionID, s *domain.Session) {
		if s == nil || s.Agent() != domain.AgentNative || m.runtimes[sid] == nil {
			return
		}
		m.restart[sid] = true
	}
	if id != "" {
		mark(id, m.sessions[id])
		return
	}
	for sid := range m.runtimes {
		mark(sid, m.sessions[sid])
	}
}

func (m *Manager) registerSession(ctx context.Context, s *domain.Session) (domain.SessionSnapshot, error) {
	m.chatMu.Lock()
	defer m.chatMu.Unlock()
	if m.cfg.ChatFolders != nil {
		if err := m.joinChatFolder(ctx, s); err != nil {
			return domain.SessionSnapshot{}, err
		}
	}
	return m.registerSessionLocked(ctx, s)
}

func (m *Manager) registerSessionLocked(ctx context.Context, s *domain.Session) (domain.SessionSnapshot, error) {
	if err := m.checkCLI(s.Agent()); err != nil {
		return domain.SessionSnapshot{}, err
	}
	if err := m.checkFolder(s.Cwd(), domain.NoFolder); err != nil {
		return domain.SessionSnapshot{}, err
	}
	s.Touch(m.cfg.Now().UTC())
	snapshot := s.Snapshot()
	if err := m.cfg.Repo.Save(ctx, snapshot); err != nil {
		return domain.SessionSnapshot{}, err
	}
	m.mu.Lock()
	m.sessions[snapshot.ID] = s
	m.mu.Unlock()
	return snapshot, nil
}

// ListSessions returns persisted sessions in creation order.
func (m *Manager) ListSessions(ctx context.Context) ([]domain.SessionSnapshot, error) {
	snaps, err := m.cfg.Repo.List(ctx)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	for i := range snaps {
		if s := m.sessions[snaps[i].ID]; s != nil {
			live := s.Snapshot()
			snaps[i].BackgroundTasks = live.BackgroundTasks
			snaps[i].Goal = live.Goal
			snaps[i].Todos = live.Todos
			snaps[i].Jobs = live.Jobs
		}
	}
	m.mu.Unlock()
	m.markGoneFolders(snaps)
	return snaps, nil
}

// GetSession returns a snapshot, restoring the session into memory if needed.
func (m *Manager) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	// Runtime goroutines mutate sessions under m.mu.
	m.mu.Lock()
	snap := []domain.SessionSnapshot{s.Snapshot()}
	m.mu.Unlock()
	m.markGoneFolders(snap)
	return snap[0], nil
}

// Restore loads persisted sessions into memory, normalizing statuses left
// over from a previous process (running becomes interrupted, idle detached)
// and persisting the normalized state.
func (m *Manager) Restore(ctx context.Context) ([]domain.SessionSnapshot, error) {
	snaps, err := m.cfg.Repo.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.SessionSnapshot, 0, len(snaps))
	for _, snap := range snaps {
		s, err := domain.RestoreSession(snap)
		if err != nil {
			continue
		}
		if err := m.restoreNativeGoal(ctx, s); err != nil {
			return out, err
		}
		m.mu.Lock()
		m.sessions[s.ID()] = s
		m.mu.Unlock()
		cur := s.Snapshot()
		// Whatever the saved status, no process of the previous run can
		// answer its requests any more.
		if first := m.closeLeftoverRequests(cur.ID); first != nil {
			s.InterruptedWithRequest(first)
			cur = s.Snapshot()
		}
		if snap.Status == domain.StatusRunning || snap.Status == domain.StatusIdle {
			m.stopLeftoverItems(cur.ID)
		}
		if snap.Status == domain.StatusRunning {
			m.publishInterrupted(cur.ID, domain.ExitServerRestart)
		}
		if cur.AutoContinue {
			m.armAutoContinue(cur.ID, true, cur.Interruption.ResumeAfter)
		}
		if !cur.Equal(snap) {
			if err := m.cfg.Repo.Save(ctx, cur); err != nil {
				return out, err
			}
			// Persisted history must show how the previous run ended.
			m.cfg.Bus.Publish(domain.Event{SessionID: cur.ID, Type: domain.EventSessionState, Session: &cur})
		}
		out = append(out, cur)
	}
	return out, nil
}

// closeLeftoverRequests marks requests the previous process never resolved
// as stale, so replayed history doesn't show them as answerable.
func (m *Manager) closeLeftoverRequests(id domain.SessionID) *domain.Request {
	if m.cfg.History == nil {
		return nil
	}
	var first *domain.Request
	open := map[domain.RequestID]*domain.Request{}
	var order []domain.RequestID
	for _, ev := range m.cfg.History.Requests(id) {
		switch {
		case ev.Request == nil:
		case ev.Type == domain.EventRequestOpened:
			open[ev.Request.ID] = ev.Request
			order = append(order, ev.Request.ID)
		case ev.Type == domain.EventRequestResolved:
			delete(open, ev.Request.ID)
		}
	}
	for _, rid := range order {
		if req := open[rid]; req != nil {
			delete(open, rid)
			req.MarkStale()
			m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventRequestResolved, Request: req})
			if first == nil {
				first = req
			}
		}
	}
	return first
}

// stopLeftoverItems stops what the turn a previous process was running
// left unfinished in the log: nothing of it runs any more, not even
// background work, which died with the process.
func (m *Manager) stopLeftoverItems(id domain.SessionID) {
	if m.cfg.History == nil {
		return
	}
	open := map[domain.ItemID]domain.Item{}
	for _, ev := range m.cfg.History.History(id, 0) {
		if ev.Type != domain.EventItemUpdated || ev.Item == nil {
			continue
		}
		item := *ev.Item
		item.OutlivesTurn = false
		if item.Status.Terminal() {
			delete(open, item.ID)
		} else {
			open[item.ID] = item
		}
	}
	for _, item := range domain.LeftByTurn(open) {
		m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventItemUpdated, Item: &item})
	}
}

// SendMessage starts a new turn: it lazily attaches (or resumes) the agent
// runtime, records the user message and forwards it to the agent.
func (m *Manager) SendMessage(ctx context.Context, id domain.SessionID, text string) error {
	return m.SendInput(ctx, id, text, nil)
}

// SendInput starts a turn with text and attached images; the runtime must
// take images when there are any.
func (m *Manager) SendInput(ctx context.Context, id domain.SessionID, text string, images []Image) error {
	return m.sendInput(ctx, id, text, images, inputOptions{})
}

type inputOptions struct {
	goal         *GoalCommand
	reviewResult chan<- domain.TurnResult
	// autoReview identifies the review session that owns this automated turn.
	autoReview domain.SessionID
	onRecorded func()
	messageID  domain.ItemID
}

// WithSessionReferences enables resolving @[Title](chamber-session:...) mentions.
func (m *Manager) WithSessionReferences(r SessionReferenceResolver) *Manager {
	m.refs = r
	return m
}

func (m *Manager) IsAutoReviewed(id domain.SessionID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reviewOwners[id] != ""
}

func (m *Manager) resolveOutbound(ctx context.Context, id domain.SessionID, text string) (string, SessionReferenceContext, error) {
	cleaned, refs, err := domain.ParseSessionMentions(text)
	if err != nil {
		return "", SessionReferenceContext{}, err
	}
	if len(refs) == 0 || m.refs == nil {
		return text, SessionReferenceContext{}, nil
	}
	refCtx, err := m.refs.Resolve(ctx, id, refs)
	if err != nil {
		return "", SessionReferenceContext{}, err
	}
	if refCtx.PromptBlock == "" {
		return cleaned, refCtx, nil
	}
	return cleaned + "\n\n" + refCtx.PromptBlock, refCtx, nil
}

func (m *Manager) recordContextItem(s *domain.Session, turn domain.TurnID, refCtx SessionReferenceContext) {
	if len(refCtx.Sources) == 0 {
		return
	}
	item, err := domain.NewItem(domain.ItemID(m.cfg.NewID()), s.ID(), turn, "", domain.ItemContext)
	if err != nil {
		return
	}
	raw, err := json.Marshal(refCtx.Sources)
	if err != nil {
		return
	}
	item.Input = raw
	if err := item.SetStatus(domain.ItemCompleted); err != nil {
		return
	}
	m.cfg.Bus.Publish(domain.Event{SessionID: s.ID(), Type: domain.EventItemUpdated, Item: item})
}

func (m *Manager) sendInput(ctx context.Context, id domain.SessionID, text string, images []Image, options inputOptions) error {
	s, err := m.session(ctx, id)
	if err != nil {
		return err
	}
	var unlockAGY func()
	if s.Agent() == domain.AgentAntigravity {
		unlockAGY = m.lockAGY(id)
		defer func() {
			if unlockAGY != nil {
				unlockAGY()
			}
		}()
	}
	outbound, refCtx, err := m.resolveOutbound(ctx, id, text)
	if err != nil {
		return err
	}
	m.mu.Lock()
	err = s.Workable()
	if err == nil && m.reviewOwners[id] != options.autoReview {
		err = ErrAutoReviewOwnsSession
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	turn := domain.TurnID(m.cfg.NewID())
	recordsMessage := options.goal == nil || options.goal.Kind == "set"
	message := options.messageID
	if message == "" {
		message = domain.ItemID(m.cfg.NewID())
	}
	m.mu.Lock()
	// A running turn keeps its runtime; the restart waits for the next turn.
	var stale []*domain.Request
	var retired AgentRuntime
	// A pending restart waits for background work; a quota-cut turn's agent
	// goes at once, or its late end would finish this turn.
	if s.Status() != domain.StatusRunning && (m.quotaCut[id] || (m.restart[id] && s.Snapshot().BackgroundTasks == 0)) {
		retired, stale = m.detachRuntime(s)
	}
	m.mu.Unlock()
	if retired != nil {
		_ = retired.Close()
	}
	m.publishStale(id, stale)
	rt, err := m.ensureRuntime(ctx, s)
	if err != nil {
		return err
	}

	m.mu.Lock()
	if m.reviewOwners[id] != options.autoReview {
		err = ErrAutoReviewOwnsSession
	} else {
		err = s.TurnStarted()
	}
	if err == nil {
		delete(m.stopping, id)
		now := m.cfg.Now().UTC()
		s.Touch(now)
		// Sending is looking: the owner's own message is never news.
		if recordsMessage && OriginOf(ctx) == "" {
			_ = s.MarkSeen(message, now)
		}
		if recordsMessage && s.Title() == "" {
			seed := text
			if s.Agent() == domain.AgentNative {
				seed = nativeLocalFileNames(nativeImageReferences(seed, images))
			}
			s.Name(titleFromText(seed), domain.TitleMessage)
			if m.sessionTitler(s.Agent(), rt) != nil {
				m.titleSeed[id] = seed
			}
		}
	}
	snap := s.Snapshot()
	m.mu.Unlock()
	if unlockAGY != nil {
		unlockAGY()
		unlockAGY = nil
	}
	if err != nil {
		return err
	}
	var sendErr error
	sent := false
	defer func() {
		if sent {
			return
		}
		// Clients saw the turn start: end it, failed, so none waits on it.
		m.mu.Lock()
		_ = s.TurnCompleted()
		var result *domain.TurnResult
		if sendErr != nil {
			result = &domain.TurnResult{IsError: true, AutoReview: options.autoReview != "", Error: fmt.Sprintf("The message could not be sent: %v", sendErr)}
		}
		s.NoteTurnEnd(m.cfg.Now(), result)
		if result != nil {
			m.notifyTurnEndLocked(id, *result)
		}
		m.mu.Unlock()
		if result != nil {
			m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventTurnEnded, Result: result})
		}
		m.settle(s)
		m.armIdle(s, rt)
	}()
	m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventTurnStarted, Session: &snap})
	if recordsMessage {
		if sendErr = m.recordUserItem(s, message, turn, OriginOf(ctx), SenderOf(ctx), text, images...); sendErr != nil {
			return sendErr
		}
		m.recordContextItem(s, turn, refCtx)
		if options.onRecorded != nil {
			options.onRecorded()
		}
	}
	if _, sendErr = m.save(ctx, s); sendErr != nil {
		return sendErr
	}
	send := func() error { return rt.Send(ctx, turn, outbound) }
	switch {
	case options.autoReview != "":
		send = func() error {
			sender, ok := rt.(autoReviewSender)
			if !ok {
				return ErrInvalidNativeReview
			}
			return sender.SendAutoReview(ctx, turn, text, id == options.autoReview, options.reviewResult)
		}
	case options.reviewResult != nil:
		send = func() error {
			sender, ok := rt.(reviewHandoffSender)
			if !ok {
				return ErrInvalidNativeReview
			}
			return sender.SendReviewHandoff(ctx, turn, text, options.reviewResult)
		}
	case options.goal != nil:
		send = func() error {
			sender, ok := rt.(nativeGoalSender)
			if !ok {
				return ErrInvalidNativeGoal
			}
			return sender.SendGoal(ctx, turn, *options.goal, images)
		}
	case len(images) > 0:
		send = func() error {
			sender, ok := rt.(ImageSender)
			if !ok {
				return ErrImagesUnsupported
			}
			return sender.SendImages(ctx, turn, outbound, images)
		}
	}
	if sendErr = send(); sendErr != nil {
		return sendErr
	}
	sent = true
	return nil
}

func (m *Manager) recordUserItem(s *domain.Session, id domain.ItemID, turn domain.TurnID, origin domain.Origin, sender domain.SessionID, text string, images ...Image) error {
	item, err := domain.NewItem(id, s.ID(), turn, "", domain.ItemUserMessage)
	if err != nil {
		return err
	}
	item.Text = text
	item.Origin = origin
	item.SenderID = sender
	for _, img := range images {
		item.Images = append(item.Images, img.ID)
	}
	if err := item.SetStatus(domain.ItemCompleted); err != nil {
		return err
	}
	m.cfg.Bus.Publish(domain.Event{SessionID: s.ID(), Type: domain.EventItemUpdated, Item: item})
	return nil
}

// Steer appends input to the running turn; an idle session starts a new turn.
func (m *Manager) Steer(ctx context.Context, id domain.SessionID, text string) error {
	s, err := m.session(ctx, id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	rt := m.runtimes[id]
	running := s.Status() == domain.StatusRunning
	reviewing := m.reviewOwners[id] != ""
	m.mu.Unlock()
	if reviewing {
		return ErrAutoReviewOwnsSession
	}
	if rt == nil || !running {
		return m.SendMessage(ctx, id, text)
	}
	outbound, refCtx, err := m.resolveOutbound(ctx, id, text)
	if err != nil {
		return err
	}
	// Recorded once the agent took it: input it never got is not said.
	if err := rt.Steer(ctx, outbound); err != nil {
		// The turn ended before its end reached us: once it has, the
		// input goes out as the next message.
		if errors.Is(err, ErrNoActiveTurn) && m.awaitTurnEnd(ctx, s) {
			return m.SendMessage(ctx, id, text)
		}
		return err
	}
	message := domain.ItemID(m.cfg.NewID())
	if err := m.recordUserItem(s, message, "", OriginOf(ctx), SenderOf(ctx), text); err != nil {
		return err
	}
	m.recordContextItem(s, "", refCtx)
	if OriginOf(ctx) != "" {
		return nil
	}
	// The owner wrote, so they have seen the session; a failed save only
	// costs the mark.
	_, _ = m.MarkSeen(ctx, id, message)
	return nil
}

// Quotas returns every cached quota snapshot.
func (m *Manager) Quotas(ctx context.Context) ([]domain.QuotaSnapshot, error) {
	if m.cfg.Quotas == nil {
		return nil, nil
	}
	return m.cfg.Quotas.ListQuotas(ctx)
}

// RefreshQuota fetches and caches live rate limits for an agent.
func (m *Manager) RefreshQuota(ctx context.Context, agent domain.AgentKind) (domain.QuotaSnapshot, error) {
	if m.cfg.QuotaProvider == nil {
		return domain.QuotaSnapshot{}, ErrQuotasUnsupported
	}
	if err := m.checkCLI(agent); err != nil {
		return domain.QuotaSnapshot{}, err
	}
	q, err := m.cfg.QuotaProvider.RateLimits(ctx, agent)
	if err != nil {
		return domain.QuotaSnapshot{}, err
	}
	return *m.cacheQuota(ctx, q), nil
}

// StopTask stops a background subagent task on the session's runtime;
// ErrNoRuntime says no agent runs.
func (m *Manager) CancelNativeJob(ctx context.Context, id domain.SessionID, jobID string) (domain.Job, error) {
	if _, err := m.GetSession(ctx, id); err != nil {
		return domain.Job{}, err
	}
	if m.cfg.NativeJobs == nil {
		return domain.Job{}, ErrJobNotFound
	}
	return m.cfg.NativeJobs.Kill(id, jobID, "cancelled by user", false)
}

func (m *Manager) StopTask(ctx context.Context, id domain.SessionID, taskID string) error {
	if _, err := m.session(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	rt := m.runtimes[id]
	m.mu.Unlock()
	if rt == nil {
		return ErrNoRuntime
	}
	return rt.StopTask(ctx, taskID)
}

// SetApprovalReviewer changes who reviews the session's approval requests.
// A running runtime that supports it switches at once; otherwise the value
// applies when the agent is next started.
func (m *Manager) SetApprovalReviewer(ctx context.Context, id domain.SessionID, r domain.ApprovalReviewer) (domain.SessionSnapshot, error) {
	s, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	m.mu.Lock()
	old := s.ApprovalReviewer()
	err = s.SetApprovalReviewer(r)
	rt := m.runtimes[id]
	m.mu.Unlock()
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	undo := func() {
		m.mu.Lock()
		_ = s.SetApprovalReviewer(old)
		m.mu.Unlock()
	}
	setter, live := rt.(ApprovalReviewerSetter)
	if live {
		if err := setter.SetApprovalReviewer(ctx, r); err != nil {
			undo()
			return domain.SessionSnapshot{}, err
		}
	}
	snap, err := m.announce(ctx, s)
	if err != nil {
		undo()
		if live {
			_ = setter.SetApprovalReviewer(context.Background(), old)
		}
		return domain.SessionSnapshot{}, err
	}
	return snap, nil
}

// SetModel chooses the session's model and reasoning effort. A runtime that
// can switch does so at once; otherwise the agent is restarted (resuming
// the conversation) now if idle, or before the next turn.
func (m *Manager) SetStepLimit(ctx context.Context, id domain.SessionID, stepLimit int) (domain.SessionSnapshot, error) {
	if err := domain.ValidateStepLimit(stepLimit); err != nil {
		return domain.SessionSnapshot{}, err
	}
	s, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	m.mu.Lock()
	oldLimit := s.Snapshot().StepLimit
	oldRestart := m.restart[id]
	if err := s.SetStepLimit(stepLimit); err != nil {
		m.mu.Unlock()
		return domain.SessionSnapshot{}, err
	}
	if m.runtimes[id] != nil {
		m.restart[id] = true
	}
	m.mu.Unlock()
	snap, err := m.save(ctx, s)
	if err != nil {
		m.mu.Lock()
		_ = s.SetStepLimit(oldLimit)
		if oldRestart {
			m.restart[id] = true
		} else {
			delete(m.restart, id)
		}
		m.mu.Unlock()
		return domain.SessionSnapshot{}, err
	}
	m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventSessionState, Session: &snap})
	return snap, nil
}

func (m *Manager) SetModel(ctx context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error) {
	s, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	m.mu.Lock()
	oldModel, oldEffort := s.Model()
	err = s.SetModel(model, effort)
	rt := m.runtimes[id]
	m.mu.Unlock()
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if rt != nil {
		err := ErrRestartRequired
		if setter, ok := rt.(ModelSetter); ok {
			err = setter.SetModel(ctx, model, effort)
		}
		switch {
		case errors.Is(err, ErrRestartRequired):
			var stale []*domain.Request
			m.mu.Lock()
			if s.Status() == domain.StatusRunning || s.Snapshot().BackgroundTasks > 0 {
				m.restart[id] = true
			} else {
				stale = m.retire(s)
			}
			m.mu.Unlock()
			m.publishStale(id, stale)
		case err != nil:
			m.mu.Lock()
			_ = s.SetModel(oldModel, oldEffort)
			m.mu.Unlock()
			return domain.SessionSnapshot{}, err
		}
	}
	// Runtime RPCs can complete after the turn ends or the runtime exits.
	// Persist the current session, rather than the state before the RPC.
	snap, err := m.save(ctx, s)
	if err != nil {
		m.mu.Lock()
		_ = s.SetModel(oldModel, oldEffort)
		m.mu.Unlock()
		if setter, ok := rt.(ModelSetter); ok {
			_ = setter.SetModel(context.Background(), oldModel, oldEffort)
		}
		return domain.SessionSnapshot{}, err
	}
	m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventSessionState, Session: &snap})
	return snap, nil
}

// retire detaches and closes the session's runtime so the next turn starts
// a fresh one. Callers hold m.mu; the session must not be running. The
// requests the runtime left open can't be answered any more: they are
// returned stale for the caller to publish (see publishStale) once it lets
// go of m.mu. Its unfinished items are stopped as it closes (see detach).
func (m *Manager) detachRuntime(s *domain.Session) (AgentRuntime, []*domain.Request) {
	delete(m.restart, s.ID())
	delete(m.quotaCut, s.ID())
	rt := m.runtimes[s.ID()]
	if rt == nil {
		return nil, nil
	}
	delete(m.runtimes, s.ID())
	s.RuntimeExited(domain.ExitIdleTimeout)
	stale := m.takeStale(s.ID())
	for _, req := range stale {
		req.MarkStale()
	}
	return rt, stale
}

func (m *Manager) retire(s *domain.Session) []*domain.Request {
	rt, stale := m.detachRuntime(s)
	if rt != nil {
		go func() { _ = rt.Close() }()
	}
	return stale
}

// publishStale tells clients the requests can't be answered any more.
func (m *Manager) publishStale(id domain.SessionID, stale []*domain.Request) {
	for _, req := range stale {
		m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventRequestResolved, Request: req})
	}
}

// Models lists the models an agent offers.
func (m *Manager) Models(ctx context.Context, agent domain.AgentKind) ([]ModelInfo, error) {
	if m.cfg.Models == nil {
		return nil, ErrModelsUnsupported
	}
	if err := m.checkCLI(agent); err != nil {
		return nil, err
	}
	return m.cfg.Models.Models(ctx, agent)
}

// ModelsInFolder asks a contextual catalog, retaining legacy catalogs.
func (m *Manager) ModelsInFolder(ctx context.Context, agent domain.AgentKind, cwd string) ([]ModelInfo, error) {
	if err := m.checkCLI(agent); err != nil {
		return nil, err
	}
	if catalog, ok := m.cfg.Models.(FolderModelCatalog); ok {
		return catalog.ModelsInFolder(ctx, agent, cwd)
	}
	return m.Models(ctx, agent)
}

// Interrupt stops the current turn; ErrNoRuntime says no agent runs.
func (m *Manager) Interrupt(ctx context.Context, id domain.SessionID) error {
	if _, err := m.session(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	rt := m.runtimes[id]
	if rt != nil {
		m.stopping[id] = true
	}
	m.mu.Unlock()
	if rt == nil {
		return ErrNoRuntime
	}
	return rt.Interrupt(ctx)
}

// Account reports the agent's login state.
func (m *Manager) Account(ctx context.Context, agent domain.AgentKind) (AccountInfo, error) {
	if m.cfg.Accounts == nil {
		return AccountInfo{}, ErrAccountsUnsupported
	}
	if m.checkCLI(agent) != nil {
		return AccountInfo{Agent: agent, CLIMissing: true}, nil
	}
	return m.cfg.Accounts.Account(ctx, agent)
}

// StartLogin begins the agent's device-code login.
func (m *Manager) StartLogin(ctx context.Context, agent domain.AgentKind) (LoginChallenge, error) {
	if m.cfg.Accounts == nil {
		return LoginChallenge{}, ErrAccountsUnsupported
	}
	if err := m.checkCLI(agent); err != nil {
		return LoginChallenge{}, err
	}
	return m.cfg.Accounts.StartLogin(ctx, agent)
}

// Close detaches and terminates every attached runtime.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	runtimes := m.runtimes
	m.runtimes = map[domain.SessionID]AgentRuntime{}
	for _, t := range m.idle {
		t.Stop()
	}
	for _, t := range m.resume {
		t.Stop()
	}
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, rt := range runtimes {
		wg.Go(func() { _ = rt.Close() })
	}
	wg.Wait()
}

func (m *Manager) session(ctx context.Context, id domain.SessionID) (*domain.Session, error) {
	m.mu.Lock()
	s, deleted := m.sessions[id], m.deleted[id]
	m.mu.Unlock()
	if s != nil {
		return s, nil
	}
	if deleted {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, id)
	}
	snap, err := m.cfg.Repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	s, err = domain.RestoreSession(snap)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// A concurrent caller may have loaded it meanwhile; keep one instance.
	if existing := m.sessions[id]; existing != nil {
		return existing, nil
	}
	if m.deleted[id] {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, id)
	}
	m.sessions[id] = s
	return s, nil
}

// ensureRuntime attaches a runtime to the session, resuming when the session
// already has a native id.
func (m *Manager) ensureRuntime(ctx context.Context, s *domain.Session) (AgentRuntime, error) {
	// Another sender's attach may be writing it.
	m.mu.Lock()
	native := s.NativeID()
	m.mu.Unlock()
	return m.ensureRuntimeForUnlocked(ctx, s, native, false, false, nil)
}

func (m *Manager) ensureRuntimeFor(ctx context.Context, s *domain.Session, nativeID string, passive, fork bool, office []string) (AgentRuntime, error) {
	if s.Agent() == domain.AgentAntigravity {
		unlock := m.lockAGY(s.ID())
		defer unlock()
	}
	return m.ensureRuntimeForUnlocked(ctx, s, nativeID, passive, fork, office)
}

func (m *Manager) lockAGY(id domain.SessionID) func() {
	value, _ := m.agyOperations.LoadOrStore(id, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func (m *Manager) ensureRuntimeForUnlocked(ctx context.Context, s *domain.Session, nativeID string, passive, fork bool, office []string) (AgentRuntime, error) {
	m.mu.Lock()
	if rt := m.runtimes[s.ID()]; rt != nil {
		if timer := m.idle[s.ID()]; timer != nil {
			timer.Stop()
			delete(m.idle, s.ID())
		}
		m.mu.Unlock()
		return rt, nil
	}
	if m.closed {
		m.mu.Unlock()
		return nil, ErrManagerClosed
	}
	req := StartRequest{
		SessionID:     s.ID(),
		Agent:         s.Agent(),
		Cwd:           s.Cwd(),
		StepLimit:     s.Snapshot().StepLimit,
		ChatWorkspace: s.ChatWorkspace(),
		NativeID:      nativeID,
		Fork:          fork,
		Passive:       passive,

		ApprovalReviewer: s.ApprovalReviewer(),
		PermissionMode:   s.PermissionMode(),
	}
	req.Model, req.Effort = s.Model()
	if worktree := s.Worktree(); worktree != nil {
		req.WorktreeRepo = worktree.Repo
	}
	if fork && len(office) > 0 {
		req.ForkOf, req.ForkOfficeAttachments = s.ForkOf(), office
	}
	presetID := s.Preset()
	snapshot := s.Snapshot()
	m.mu.Unlock()
	if presetID != "" {
		if m.cfg.Presets == nil {
			return nil, fmt.Errorf("%w: %s", ErrPresetNotFound, presetID)
		}
		preset, err := m.cfg.Presets.ResolveFor(ctx, snapshot, presetID)
		if err != nil {
			return nil, err
		}
		req.PresetID, req.Preset = presetID, preset
	}

	if err := m.checkFolder(req.Cwd, domain.FolderGone); err != nil {
		return nil, err
	}
	if !passive {
		if err := m.checkCLI(req.Agent); err != nil {
			return nil, err
		}
	}
	// The runtime's error names its agent already.
	rt, err := m.cfg.Runtimes.Start(ctx, req)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = rt.Close()
		return nil, ErrManagerClosed
	}
	if existing := m.runtimes[s.ID()]; existing != nil {
		m.mu.Unlock()
		_ = rt.Close()
		return existing, nil
	}
	if settings, ok := rt.(RuntimeSettings); ok {
		model, effort, mode := settings.SelectedSettings()
		_ = s.SetModel(model, effort)
		_ = s.SetPermissionMode(mode)
	}
	err = s.RuntimeAttached(rt.NativeID())
	if err == nil {
		m.runtimes[s.ID()] = rt
	}
	m.mu.Unlock()
	if err != nil {
		_ = rt.Close()
		return nil, err
	}
	go m.consume(s, rt)
	// An agent may sit idle without ever ending a turn (a fork waiting for
	// its first message, a send that fails); a turn that runs outlasts this.
	m.armIdle(s, rt)
	return rt, nil
}

// spawnSubagent creates and attaches a child session for an agent-spawned
// subagent thread.
func (m *Manager) spawnSubagent(parent *domain.Session, sp *domain.SubagentSpawn) {
	m.chatMu.Lock()
	defer m.chatMu.Unlock()
	m.mu.Lock()
	live := m.sessions[parent.ID()] == parent
	m.mu.Unlock()
	if !live || m.reattachSubagent(parent, sp.ThreadID) {
		return
	}
	ctx := context.Background()
	id, releaseID := m.reserveChildSessionID(ctx, sp.ThreadID)
	defer releaseID()
	child, err := domain.NewChildSession(id, parent.Agent(), parent.Cwd(), parent.ID())
	if err != nil {
		return
	}
	if parent.Agent() == domain.AgentNative {
		if err := child.SetPreset(parent.Preset()); err != nil {
			return
		}
	}
	if err := child.SetChatWorkspace(parent.ChatWorkspace()); err != nil {
		return
	}
	if sp.Title != "" {
		child.Rename(sp.Title)
	}
	if err := m.cfg.Repo.Save(ctx, child.Snapshot()); err != nil {
		return
	}
	if parent.Agent() == domain.AgentNative && m.cfg.CopyNativeOverrides != nil {
		_ = m.cfg.CopyNativeOverrides(ctx, parent.ID(), id)
	}
	m.mu.Lock()
	m.sessions[id] = child
	m.mu.Unlock()

	snap := child.Snapshot()
	m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventSessionState, Session: &snap})
	if _, err := m.ensureRuntimeFor(ctx, child, sp.ThreadID, true, false, nil); err != nil {
		return
	}
	m.settle(child)
}

// reattachSubagent resumes a known child thread a resumed parent reports
// again, rather than creating a duplicate child session.
func (m *Manager) reattachSubagent(parent *domain.Session, threadID string) bool {
	m.mu.Lock()
	var child *domain.Session
	for _, s := range m.sessions {
		if s.ParentID() == parent.ID() && s.NativeID() == threadID {
			child = s
			break
		}
	}
	m.mu.Unlock()
	if child == nil {
		return false
	}
	// The idle unload unsubscribed the thread; resume subscribes again.
	ctx := context.Background()
	if _, err := m.ensureRuntimeFor(ctx, child, threadID, false, false, nil); err != nil {
		return true
	}
	m.settle(child)
	return true
}

// consume pumps runtime events into the bus and applies state changes until
// the runtime exits.
func (m *Manager) consume(s *domain.Session, rt AgentRuntime) {
	// open tracks unfinished items, failed if the process dies under them.
	open := map[domain.ItemID]domain.Item{}
	// A runtime's own task snapshot, once seen, is authoritative: an item
	// whose completion notice never arrives must not keep it busy.
	backgroundCount, snapshotSeen := 0, false
	background := func() int {
		if snapshotSeen {
			return backgroundCount
		}
		return countBackgroundItems(open)
	}
	hold := m.answerLock(s.ID())
	for ev := range rt.Events() {
		if err := ev.Valid(); err != nil {
			continue
		}
		hold.Lock()
		ev.SessionID = s.ID()
		quotaEvent := ev.Type == domain.EventQuota
		if quotaEvent {
			m.quotaEventsMu.Lock()
		}
		// Record request/session state before publishing, so a client that
		// reacts to the event immediately can answer without racing us.
		m.mu.Lock()
		if m.runtimes[s.ID()] != rt {
			// A retired runtime still flushing output; its session moved on.
			m.mu.Unlock()
			if quotaEvent {
				m.quotaEventsMu.Unlock()
			}
			hold.Unlock()
			continue
		}
		if ev.Type == domain.EventBackgroundWork {
			wasBusy := backgroundCount > 0
			backgroundCount, snapshotSeen = *ev.BackgroundCount, true
			s.SetBackgroundTasks(background())
			snap := s.Snapshot()
			finished := wasBusy && backgroundCount == 0
			m.mu.Unlock()
			m.cfg.Bus.Publish(domain.Event{SessionID: s.ID(), Type: domain.EventSessionState, Session: &snap})
			if finished {
				m.armIdle(s, rt)
			}
			hold.Unlock()
			continue
		}
		if ev.Type == domain.EventGoal {
			s.SetGoal(ev.Goal)
			snap := s.Snapshot()
			m.mu.Unlock()
			m.cfg.Bus.Publish(domain.Event{SessionID: s.ID(), Type: domain.EventSessionState, Session: &snap})
			hold.Unlock()
			continue
		}
		if ev.Type == domain.EventTodo {
			s.SetTodos(ev.Todos)
			snap := s.Snapshot()
			m.mu.Unlock()
			m.cfg.Bus.Publish(domain.Event{SessionID: s.ID(), Type: domain.EventSessionState, Session: &snap})
			hold.Unlock()
			continue
		}
		if ev.Type == domain.EventJobs {
			s.SetJobs(ev.Jobs)
			snap := s.Snapshot()
			m.mu.Unlock()
			m.cfg.Bus.Publish(domain.Event{SessionID: s.ID(), Type: domain.EventSessionState, Session: &snap})
			hold.Unlock()
			continue
		}
		// A root's own turns start in SendInput; the runtime starting one
		// itself (after background work) only counts when idle. Subagents
		// start every turn this way.
		if ev.Type == domain.EventTurnStarted && s.ParentID() == "" {
			if s.Status() != domain.StatusIdle || s.TurnStarted() != nil {
				m.mu.Unlock()
				hold.Unlock()
				continue
			}
			m.mu.Unlock()
			if snap, err := m.save(context.Background(), s); err == nil {
				ev.Session = &snap
				m.cfg.Bus.Publish(ev)
			}
			hold.Unlock()
			continue
		}
		quotaStop := false
		backgroundFinished := false
		backgroundChanged := false
		var left []domain.Item
		switch ev.Type {
		case domain.EventTurnStarted:
			if s.ParentID() != "" {
				_ = s.TurnStarted()
			}
		case domain.EventTitle:
			changed := s.Name(clipTitle(ev.Title), domain.TitleAgent)
			m.mu.Unlock()
			if changed {
				m.settle(s)
			}
			hold.Unlock()
			continue
		case domain.EventItemUpdated:
			previousCount := s.Snapshot().BackgroundTasks
			if ev.Item.Status.Terminal() {
				if prev, ok := open[ev.Item.ID]; ok && prev.OutlivesTurn {
					backgroundFinished = true
				}
				delete(open, ev.Item.ID)
			} else {
				open[ev.Item.ID] = *ev.Item
			}
			s.SetBackgroundTasks(background())
			backgroundChanged = previousCount != s.Snapshot().BackgroundTasks
		case domain.EventTextDelta:
			// Keep the streamed text, so a crash fails the item with it
			// rather than with the empty snapshot taken at its start.
			if item, ok := open[ev.Delta.ItemID]; ok {
				item.AppendText(ev.Delta.Text)
				open[ev.Delta.ItemID] = item
			}
		case domain.EventQuota:
			ev.Quota = m.cacheQuota(context.Background(), *ev.Quota)
			quotaStop = ev.Quota.Reached && s.QuotaExhausted(ev.Quota.ResetsAt()) == nil
			if quotaStop {
				m.quotaCut[s.ID()] = true
			}
		case domain.EventTurnEnded:
			delete(m.quotaCut, s.ID())
			ev.Result = m.markStopped(s.ID(), ev.Result)
			if cutShort(ev.Result) {
				left = domain.LeftByTurn(open)
				for _, item := range left {
					delete(open, item.ID)
				}
			}
			if ev.Result != nil && ev.Result.InterruptionReason != "" {
				_ = s.TurnInterrupted(ev.Result.InterruptionReason)
			} else {
				_ = s.TurnCompleted()
			}
			s.NoteTurnEnd(m.cfg.Now(), ev.Result)
			var turnRes domain.TurnResult
			if ev.Result != nil {
				turnRes = *ev.Result
			}
			m.notifyTurnEndLocked(s.ID(), turnRes)
		case domain.EventRequestOpened:
			if ev.Request.OpenedAt.IsZero() {
				ev.Request.OpenedAt = m.cfg.Now().UTC()
			}
			if m.pending[s.ID()] == nil {
				m.pending[s.ID()] = map[domain.RequestID]*domain.Request{}
			}
			m.pending[s.ID()][ev.Request.ID] = ev.Request
		case domain.EventRequestResolved:
			delete(m.pending[s.ID()], ev.Request.ID)
		}
		snap := s.Snapshot()
		m.mu.Unlock()

		for _, item := range left {
			m.cfg.Bus.Publish(domain.Event{SessionID: s.ID(), Type: domain.EventItemUpdated, Item: &item})
		}
		ev = m.cfg.Bus.Publish(ev)
		if quotaEvent {
			m.quotaEventsMu.Unlock()
		}
		if quotaStop {
			m.settle(s)
		}
		switch ev.Type {
		case domain.EventTurnStarted:
			if snap.ParentID != "" {
				m.settle(s)
			}
		case domain.EventTurnEnded:
			m.settle(s)
			m.armIdle(s, rt)
			m.nameFromTurn(s, rt, ev.Result)
		case domain.EventItemUpdated:
			if backgroundChanged {
				m.cfg.Bus.Publish(domain.Event{SessionID: s.ID(), Type: domain.EventSessionState, Session: &snap})
			}
			if backgroundFinished {
				m.armIdle(s, rt)
			}
		case domain.EventSubagentSpawned:
			// Starting its thread may take a while: not under the parent's
			// answer lock, which would hold up the parent's own events.
			go m.spawnSubagent(s, ev.Subagent)
		}
		hold.Unlock()
	}
	m.detach(s, rt, open)
}

// answerLock is the session's hold on its runtime events while an answer
// goes out (see answering).
func (m *Manager) answerLock(id domain.SessionID) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.answering[id]
	if l == nil {
		l = &sync.Mutex{}
		m.answering[id] = l
	}
	return l
}

func countBackgroundItems(open map[domain.ItemID]domain.Item) int {
	count := 0
	for _, item := range open {
		if item.OutlivesTurn {
			count++
		}
	}
	return count
}

// markStopped notes on the result of a turn the owner asked to stop that it
// was stopped; the agent's own result may not say so. Caller holds m.mu.
func (m *Manager) markStopped(id domain.SessionID, res *domain.TurnResult) *domain.TurnResult {
	if !m.stopping[id] {
		return res
	}
	delete(m.stopping, id)
	if res == nil {
		res = &domain.TurnResult{}
	} else {
		c := *res
		res = &c
	}
	res.Stopped = true
	return res
}

// cutShort tells a turn that ended before its work did: stopped,
// interrupted or failed.
func cutShort(res *domain.TurnResult) bool {
	return res != nil && (res.Stopped || res.IsError || res.InterruptionReason != "")
}

// armIdle (re)starts the timer that retires an idle runtime.
func (m *Manager) armIdle(s *domain.Session, rt AgentRuntime) {
	timeout := m.cfg.IdleTimeout
	if s.Agent() == domain.AgentCodex {
		if s.ParentID() != "" {
			return // Unloaded with its root; see retireIdle.
		}
		timeout = m.cfg.CodexIdleTimeout
	} else if s.Agent() != domain.AgentClaude && s.Agent() != domain.AgentAntigravity {
		return
	}
	if timeout <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.runtimes[s.ID()] != rt {
		return
	}
	if t := m.idle[s.ID()]; t != nil {
		t.Stop()
	}
	entry := &idleTimer{}
	entry.Timer = time.AfterFunc(timeout, func() { m.retireIdle(s, rt, entry) })
	m.idle[s.ID()] = entry
}

// idleTimer gives a timer an identity its own callback can compare.
type idleTimer struct{ *time.Timer }

// retireIdle closes the runtime if it is still current, idle and has no
// pending requests; the session becomes detached.
func (m *Manager) retireIdle(s *domain.Session, rt AgentRuntime, timer *idleTimer) {
	m.mu.Lock()
	if m.idle[s.ID()] != timer || m.runtimes[s.ID()] != rt ||
		s.Status() != domain.StatusIdle || len(m.pending[s.ID()]) > 0 || s.Snapshot().BackgroundTasks > 0 {
		m.mu.Unlock()
		return
	}
	if s.Agent() == domain.AgentCodex && m.codexFamilyBusy(s) {
		timer.Timer = time.AfterFunc(m.cfg.CodexIdleTimeout, func() { m.retireIdle(s, rt, timer) })
		m.mu.Unlock()
		return
	}
	delete(m.idle, s.ID())
	retired := []*domain.Session{s}
	if s.Agent() == domain.AgentCodex {
		// Children go with their idle root: a resumed root reattaches them.
		retired = append(retired, m.loadedDescendants(s)...)
	}
	stale := make([][]*domain.Request, len(retired))
	for i, r := range retired {
		stale[i] = m.retire(r)
	}
	m.mu.Unlock()
	for i, r := range retired {
		m.publishStale(r.ID(), stale[i])
		m.settle(r)
	}
}

// loadedDescendants lists the root's subagent sessions with a runtime.
// The caller holds m.mu.
func (m *Manager) loadedDescendants(root *domain.Session) []*domain.Session {
	var out []*domain.Session
	for id, s := range m.sessions {
		if s != root && m.runtimes[id] != nil && m.rootOf(s) == root.ID() {
			out = append(out, s)
		}
	}
	return out
}

// cacheQuota serializes read-merge-save across runtime reports and refreshes,
// so a partial report cannot erase another window.
func (m *Manager) cacheQuota(ctx context.Context, q domain.QuotaSnapshot) *domain.QuotaSnapshot {
	m.quotaMu.Lock()
	defer m.quotaMu.Unlock()
	if m.cfg.Quotas != nil {
		if prev, ok, err := m.cfg.Quotas.GetQuota(ctx, q.Agent); err == nil && ok {
			q = prev.Merge(q)
		}
		_ = m.cfg.Quotas.SaveQuota(ctx, q)
	}
	return &q
}

func (m *Manager) detach(s *domain.Session, rt AgentRuntime, open map[domain.ItemID]domain.Item) {
	m.mu.Lock()
	if m.runtimes[s.ID()] != rt {
		// Retired: what it left unfinished stops with it, unless the
		// session itself is gone.
		live := m.sessions[s.ID()] == s
		m.mu.Unlock()
		if live {
			m.stopItems(s.ID(), open)
		}
		return
	}
	delete(m.runtimes, s.ID())
	delete(m.quotaCut, s.ID())
	stale := m.takeStale(s.ID())
	reason := domain.ExitCrashed
	cutOff := s.Status() == domain.StatusRunning
	if !cutOff {
		reason = domain.ExitIdleTimeout
	}
	s.RuntimeExited(reason)
	if cutOff {
		s.NoteTurnEnd(m.cfg.Now(), nil)
		m.notifyTurnEndLocked(s.ID(), domain.TurnResult{IsError: true, InterruptionReason: reason, Error: "child runtime exited"})
	}
	if len(stale) > 0 {
		s.InterruptedWithRequest(stale[0])
	}
	delete(m.stopping, s.ID())
	m.mu.Unlock()

	for _, req := range stale {
		req.MarkStale()
		m.cfg.Bus.Publish(domain.Event{SessionID: s.ID(), Type: domain.EventRequestResolved, Request: req})
	}
	m.failItems(s.ID(), open)
	if cutOff {
		m.publishInterrupted(s.ID(), reason)
	}
	m.settle(s)
}

func (m *Manager) notifyTurnEndLocked(id domain.SessionID, res domain.TurnResult) {
	if m.turnResults == nil {
		m.turnResults = map[domain.SessionID]domain.TurnResult{}
	}
	m.turnResults[id] = res
	waiters := m.turnWaiters[id]
	delete(m.turnWaiters, id)
	for _, ch := range waiters {
		select {
		case ch <- res:
		default:
		}
	}
}

// stopItems publishes the unfinished items of a closed runtime as stopped,
// background work included.
func (m *Manager) stopItems(id domain.SessionID, open map[domain.ItemID]domain.Item) {
	items := make([]domain.Item, 0, len(open))
	for _, item := range open {
		item.OutlivesTurn = false
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	for _, item := range items {
		if item.SetStatus(domain.ItemStopped) == nil {
			m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventItemUpdated, Item: &item})
		}
	}
}

func (m *Manager) failItems(id domain.SessionID, open map[domain.ItemID]domain.Item) {
	for _, item := range open {
		if item.SetStatus(domain.ItemFailed) == nil {
			m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventItemUpdated, Item: &item})
		}
	}
}

// publishInterrupted ends a turn that was cut off, so the transcript keeps
// a record of it after the next turn starts.
func (m *Manager) publishInterrupted(id domain.SessionID, reason domain.ExitReason) {
	m.cfg.Bus.Publish(domain.Event{SessionID: id, Type: domain.EventTurnEnded,
		Result: &domain.TurnResult{InterruptionReason: reason}})
}

// takeStale removes and returns pending requests belonging to a session.
func (m *Manager) takeStale(id domain.SessionID) []*domain.Request {
	requests := m.pending[id]
	delete(m.pending, id)
	out := make([]*domain.Request, 0, len(requests))
	for _, req := range requests {
		out = append(out, req)
	}
	return out
}

// RespondRequest answers a pending blocking request.
func (m *Manager) RespondRequest(ctx context.Context, sessionID domain.SessionID, requestID domain.RequestID, answer RequestAnswer) error {
	if _, err := m.session(ctx, sessionID); err != nil {
		return err
	}
	m.mu.Lock()
	req := m.pending[sessionID][requestID]
	rt := m.runtimes[sessionID]
	if req != nil && rt != nil {
		// Claim it, so a second answer (double click, another tab) is refused.
		delete(m.pending[sessionID], requestID)
	}
	m.mu.Unlock()
	if req == nil || rt == nil {
		return fmt.Errorf("%w: %s", ErrRequestNotFound, requestID)
	}
	// The agent may reply the moment it hears the answer: its events wait
	// until the decision is in the transcript, so the reply comes after it,
	// as news to the owner who answered.
	hold := m.answerLock(sessionID)
	hold.Lock()
	defer hold.Unlock()
	if err := rt.Respond(ctx, requestID, answer); err != nil {
		m.mu.Lock()
		current := m.runtimes[sessionID] == rt
		if current {
			if m.pending[sessionID] == nil {
				m.pending[sessionID] = map[domain.RequestID]*domain.Request{}
			}
			m.pending[sessionID][requestID] = req
		} else {
			// The runtime died while we held the request, so detach never
			// saw it; nobody can answer it now.
			req.MarkStale()
		}
		m.mu.Unlock()
		if !current {
			m.cfg.Bus.Publish(domain.Event{SessionID: sessionID, Type: domain.EventRequestResolved, Request: req})
		}
		return err
	}
	data, _ := json.Marshal(answer)
	m.mu.Lock()
	_ = req.Resolve(data)
	m.mu.Unlock()
	// Answering is looking, from whichever device it came.
	decision := domain.ItemID(m.cfg.NewID())
	if OriginOf(ctx) == "" {
		_, _ = m.MarkSeen(ctx, sessionID, decision)
	}
	m.recordDecision(req, answer, decision, OriginOf(ctx))
	m.cfg.Bus.Publish(domain.Event{SessionID: sessionID, Type: domain.EventRequestResolved, Request: req})
	return nil
}

// recordDecision leaves the user's answer in the transcript as a one-line
// record, so it outlives the request card.
func (m *Manager) recordDecision(req *domain.Request, answer RequestAnswer, id domain.ItemID, origin domain.Origin) {
	item, err := domain.NewItem(id, req.SessionID, req.TurnID, "", domain.ItemDecision)
	if err != nil {
		return
	}
	item.Origin = origin
	item.Name = req.Title
	item.Decision = domain.DecisionFor(req.Kind, answer.Allow)
	item.Text = decisionText(answer)
	if item.Text == "" && req.Kind == domain.RequestQuestion && !answer.Allow {
		// A skipped question says what it asked.
		item.Text = firstQuestion(req.Payload)
	}
	_ = item.SetStatus(domain.ItemCompleted)
	m.cfg.Bus.Publish(domain.Event{SessionID: req.SessionID, Type: domain.EventItemUpdated, Item: item})
}

// firstQuestion reads the first question a question request asked.
func firstQuestion(payload json.RawMessage) string {
	var p struct {
		Input struct {
			Questions []struct {
				Question string `json:"question"`
			} `json:"questions"`
		} `json:"input"`
	}
	if json.Unmarshal(payload, &p) != nil || len(p.Input.Questions) == 0 {
		return ""
	}
	return p.Input.Questions[0].Question
}

// decisionText is the detail shown after a decision: the deny reason, the
// session-wide grant, or each question with its chosen answers.
func decisionText(a RequestAnswer) string {
	switch {
	case !a.Allow:
		return a.Message
	case len(a.Answers) > 0:
		questions := make([]string, 0, len(a.Answers))
		for q := range a.Answers {
			questions = append(questions, q)
		}
		sort.Strings(questions)
		lines := make([]string, len(questions))
		for i, q := range questions {
			lines[i] = q + " " + strings.Join(a.Answers[q], ", ")
		}
		return strings.Join(lines, "\n")
	case a.AllowForSession:
		return "for this session"
	}
	return ""
}

// PendingRequests returns every unanswered blocking request.
func (m *Manager) PendingRequests(context.Context) []domain.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Request
	for _, requests := range m.pending {
		for _, req := range requests {
			out = append(out, *req)
		}
	}
	return out
}

// clipTitle makes an agent's name one line of at most maxTitle characters.
// ClipUTF8Bytes truncates text to at most limit UTF-8 bytes, adding an ellipsis when truncated.
func ClipUTF8Bytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + "…"
}

// ClipTitle normalizes whitespace and trims a session title to maxTitle runes.
func ClipTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if r := []rune(title); len(r) > maxTitle {
		title = string(r[:maxTitle])
	}
	return title
}

func clipTitle(title string) string { return ClipTitle(title) }

// nameFromTurn asks the agent's titler, once per session, for a name after
// its first successful turn; until then the first message names it.
func (m *Manager) nameFromTurn(s *domain.Session, rt AgentRuntime, res *domain.TurnResult) {
	if res == nil || res.IsError || res.Stopped || res.InterruptionReason != "" {
		return
	}
	m.mu.Lock()
	seed, ok := m.titleSeed[s.ID()]
	delete(m.titleSeed, s.ID())
	underGoal := s.Snapshot().Goal != nil
	m.mu.Unlock()
	titler := m.sessionTitler(s.Agent(), rt)
	if !ok || titler == nil || (s.Agent() == domain.AgentNative && underGoal) {
		return
	}
	reply := res.Text
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), titleTimeout)
		defer cancel()
		title, err := titler.Title(ctx, seed, reply)
		if err != nil {
			if m.cfg.Logf != nil {
				m.cfg.Logf("session %s: no generated title: %v", s.ID(), err)
			}
			return
		}
		m.mu.Lock()
		changed := s.Name(clipTitle(title), domain.TitleAgent)
		m.mu.Unlock()
		if changed {
			m.settle(s)
		}
	}()
}

func (m *Manager) sessionTitler(agent domain.AgentKind, rt AgentRuntime) Titler {
	if configured := m.cfg.Titlers[agent]; configured != nil {
		return configured
	}
	titler, _ := rt.(Titler)
	return titler
}

const titleTimeout = time.Minute

// titleFromText names a session after its first message as it reads:
// markdown syntax dropped (the rule search snippets use), whitespace
// collapsed, and capped at the title length limit. A message of
// nothing but syntax keeps its words as typed.
func titleFromText(text string) string {
	title := domain.PlainText(text)
	if title == "" {
		title = strings.Join(strings.Fields(text), " ")
	}
	return clipTitle(title)
}

func (m *Manager) RefreshModels(ctx context.Context, agent domain.AgentKind) ([]ModelInfo, error) {
	if err := m.checkCLI(agent); err != nil {
		return nil, err
	}
	if c, ok := m.cfg.Models.(RefreshableModelCatalog); ok {
		return c.RefreshModels(ctx, agent)
	}
	return m.Models(ctx, agent)
}

// codexFamilyBusy keeps parent and child subscriptions while their family works.
// The caller holds m.mu.
func (m *Manager) codexFamilyBusy(s *domain.Session) bool {
	family := m.rootOf(s)
	for id, candidate := range m.sessions {
		if candidate.Agent() != domain.AgentCodex || m.rootOf(candidate) != family {
			continue
		}
		if candidate.Status() == domain.StatusRunning || len(m.pending[id]) > 0 || candidate.Snapshot().BackgroundTasks > 0 {
			return true
		}
	}
	return false
}

// rootOf follows parents to the family's root. The caller holds m.mu.
func (m *Manager) rootOf(s *domain.Session) domain.SessionID {
	for s.ParentID() != "" {
		parent := m.sessions[s.ParentID()]
		if parent == nil {
			break
		}
		s = parent
	}
	return s.ID()
}

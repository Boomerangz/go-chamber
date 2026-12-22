// Package domain holds the core model of go-chamber: sessions, turns, items,
// agent requests and quotas. It has no I/O and depends only on the stdlib.
package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

var (
	ErrInvalidSession    = errors.New("invalid session")
	ErrInvalidTransition = errors.New("invalid session transition")
	ErrNeedsRuntime      = errors.New("session has no attached runtime")
	ErrNativeIDMismatch  = errors.New("runtime reported a different native session id")
	ErrInvalidReviewer   = errors.New("invalid approval reviewer")
	ErrInvalidModel      = errors.New("invalid model choice")
	// ErrSessionBusy refuses to delete a session while its turn runs.
	ErrSessionBusy = errors.New("session is running: stop its turn first")
)

type SessionID string

// AgentKind names the CLI agent that backs a session.
type AgentKind string

const (
	AgentClaude      AgentKind = "claude"
	AgentCodex       AgentKind = "codex"
	AgentOpenCode    AgentKind = "opencode"
	AgentAntigravity AgentKind = "antigravity"
	AgentNative      AgentKind = "native"
)

func (k AgentKind) Valid() bool {
	return k == AgentClaude || k == AgentCodex || k == AgentOpenCode || k == AgentAntigravity || k == AgentNative
}

// IsCLI reports whether k is backed by an external CLI subprocess.
func (k AgentKind) IsCLI() bool {
	return k == AgentClaude || k == AgentCodex || k == AgentOpenCode || k == AgentAntigravity
}

type SessionStatus string

const (
	// StatusDetached: no agent process is attached; the session resumes lazily.
	StatusDetached SessionStatus = "detached"
	// StatusIdle: a process is attached and waits for input.
	StatusIdle SessionStatus = "idle"
	// StatusRunning: a turn is in progress.
	StatusRunning SessionStatus = "running"
	// StatusInterrupted: a turn ended abnormally; see Interruption.
	StatusInterrupted SessionStatus = "interrupted"
)

// ApprovalReviewer decides who reviews the agent's approval requests
// (sandbox escapes, network access, MCP prompts). Codex supports it; other
// agents ignore it.
type ApprovalReviewer string

const (
	// ReviewerDefault leaves the choice to the agent's own configuration.
	ReviewerDefault ApprovalReviewer = ""
	// ReviewerUser sends every approval request to the user.
	ReviewerUser ApprovalReviewer = "user"
	// ReviewerAuto lets the agent's reviewer subagent decide.
	ReviewerAuto ApprovalReviewer = "auto_review"
)

func (r ApprovalReviewer) Valid() bool {
	return r == ReviewerDefault || r == ReviewerUser || r == ReviewerAuto
}

// ExitReason explains why a runtime stopped or a turn was cut short.
type ExitReason string

const (
	ExitCrashed       ExitReason = "crashed"
	ExitIdleTimeout   ExitReason = "idle_timeout"
	ExitServerRestart ExitReason = "server_restart"
	ExitQuota         ExitReason = "quota"
)

// Interruption describes an abnormally ended turn. ResumeAfter is set for
// quota interruptions to the moment the rate-limit window resets.
type Interruption struct {
	Reason      ExitReason `json:"reason,omitempty"`
	ResumeAfter time.Time  `json:"resumeAfter,omitzero"`
	// WithRequest is set when the turn was cut off while it waited for the
	// owner (a question or a permission was open): the owner still owes it.
	WithRequest bool `json:"withRequest,omitempty"`
	// Request is the gist of the request that was waiting (see
	// Request.Gist), so the owner knows what they still owe.
	Request string `json:"request,omitempty"`
}

// Session is the aggregate for a conversation with one agent. The agent
// process is disposable; the session survives it and can be resumed through
// its NativeID (Claude session_id or Codex threadId).
type Session struct {
	chatWorkspace SessionID
	pinned        bool
	pinRevision   uint64
	id            SessionID
	agent         AgentKind
	cwd           string
	title         string
	titleSource   TitleSource
	nativeID      string
	parentID      SessionID
	forkOf        SessionID
	status        SessionStatus
	attached      bool
	interruption  Interruption
	autoContinue  bool
	reviewer      ApprovalReviewer
	mode          string
	preset        PresetID
	createdAt     time.Time
	activeAt      time.Time
	model         string
	effort        string
	stepLimit     int
	worktree      *Worktree
	// removingWorktree holds off turns while the worktree folder goes.
	removingWorktree bool
	archivedAt       time.Time
	seen             Seen
	endedAt          time.Time
	lastTurnFailed   bool
	backgroundTasks  int
	goal             *Goal
	todos            []TodoItem
	jobs             []Job
}

// SessionSnapshot is the persistable state of a Session.
type SessionSnapshot struct {
	Pinned      bool      `json:"pinned,omitempty"`
	PinRevision uint64    `json:"pinRevision,omitempty"`
	ID          SessionID `json:"id"`
	Agent       AgentKind `json:"agent"`
	Cwd         string    `json:"cwd"`
	// ChatWorkspace identifies the managed folder shared by a chat and its forks.
	ChatWorkspace SessionID `json:"chatWorkspace,omitempty"`
	NativeID      string    `json:"nativeId,omitempty"`
	ParentID      SessionID `json:"parentId,omitempty"`
	// ForkOf is the session this one branched off from.
	ForkOf       SessionID     `json:"forkOf,omitempty"`
	Status       SessionStatus `json:"status"`
	Title        string        `json:"title,omitempty"`
	Interruption Interruption  `json:"interruption,omitzero"`
	// AutoContinue resumes a quota-interrupted turn once the limit resets.
	AutoContinue bool `json:"autoContinue,omitempty"`
	// ApprovalReviewer is empty when the agent's own configuration decides.
	ApprovalReviewer ApprovalReviewer `json:"approvalReviewer,omitempty"`
	// PermissionMode is empty when the agent's configuration decides.
	PermissionMode string    `json:"permissionMode,omitempty"`
	CreatedAt      time.Time `json:"createdAt,omitzero"`
	// ActiveAt is the last time the user started a turn (or the creation).
	ActiveAt time.Time `json:"activeAt,omitzero"`
	// Model and Effort are empty when the agent's configuration decides.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// StepLimit overrides the global Native turn step limit when > 0.
	StepLimit int `json:"stepLimit,omitempty"`
	// Preset is the Native agent preset chosen for this session.
	Preset string `json:"preset,omitempty"`
	// Worktree is set when go-chamber created the session folder as a git worktree.
	Worktree *Worktree `json:"worktree,omitempty"`
	// ArchivedAt is set while the session is hidden from the list.
	ArchivedAt time.Time `json:"archivedAt,omitzero"`
	// FolderGone is observed when the session is listed, not kept: its
	// folder was not there (a removed worktree says so by itself).
	FolderGone bool `json:"folderGone,omitempty"`
	// Seen is where the owner last looked, on any device.
	Seen Seen `json:"seen,omitzero"`
	// EndedAt is when a turn last ended.
	EndedAt        time.Time `json:"endedAt,omitzero"`
	LastTurnFailed bool      `json:"lastTurnFailed,omitempty"`
	// BackgroundTasks is live runtime state and is cleared on restart.
	BackgroundTasks int `json:"backgroundTasks,omitempty"`
	// Goal is the runtime's last report of the session goal; like
	// BackgroundTasks it is not stored and returns when the runtime reports.
	Goal  *Goal      `json:"goal,omitempty"`
	Todos []TodoItem `json:"todos,omitempty"`
	Jobs  []Job      `json:"jobs,omitempty"`
}

func NewSession(id SessionID, agent AgentKind, cwd string) (*Session, error) {
	if err := validate(id, agent, cwd); err != nil {
		return nil, err
	}
	return &Session{id: id, agent: agent, cwd: cwd, status: StatusDetached}, nil
}

// NewChildSession creates a session spawned by another session (a subagent).
func NewChildSession(id SessionID, agent AgentKind, cwd string, parent SessionID) (*Session, error) {
	if parent == "" {
		return nil, fmt.Errorf("%w: empty parent", ErrInvalidSession)
	}
	s, err := NewSession(id, agent, cwd)
	if err != nil {
		return nil, err
	}
	s.parentID = parent
	return s, nil
}

// NewForkSession creates a session that continues the parent's
// conversation on a branch of its own; the agent assigns the native id. A
// fork of a live worktree session shares that worktree; a session whose
// worktree is gone forks into the repository it came from.
func NewForkSession(id SessionID, parent *Session, target ...AgentKind) (*Session, error) {
	if parent.nativeID == "" {
		return nil, fmt.Errorf("%w: fork before the first turn", ErrInvalidTransition)
	}
	cwd := parent.cwd
	if parent.WorktreeRemoved() {
		cwd = parent.worktree.Repo
	}
	agent := parent.agent
	if len(target) > 0 && target[0] != "" {
		agent = target[0]
	}
	s, err := NewSession(id, agent, cwd)
	if err != nil {
		return nil, err
	}
	if parent.worktree != nil && !parent.worktree.Removed {
		s.worktree = parent.Worktree()
	}
	s.forkOf = parent.id
	s.chatWorkspace = parent.chatWorkspace
	s.title = strings.TrimSpace(parent.title + " (fork)")
	if agent == parent.agent {
		s.model, s.effort, s.stepLimit, s.reviewer, s.mode = parent.model, parent.effort, parent.stepLimit, parent.reviewer, parent.mode
		if agent == AgentNative {
			s.preset = parent.preset
		}
	}
	return s, nil
}

// restoredTitleSource treats a saved name as the owner's: the source is not
// stored, and an agent must not replace a name that may have been typed.
func restoredTitleSource(title string) TitleSource {
	if title == "" {
		return TitleNone
	}
	return TitleUser
}

// RestoreSession rebuilds a session after a server restart. No process
// survives a restart, so a running turn becomes interrupted and an idle
// session becomes detached.
func RestoreSession(snap SessionSnapshot) (*Session, error) {
	if err := validate(snap.ID, snap.Agent, snap.Cwd); err != nil {
		return nil, err
	}
	s := &Session{
		id: snap.ID, agent: snap.Agent, cwd: snap.Cwd, title: snap.Title, titleSource: restoredTitleSource(snap.Title),
		nativeID: snap.NativeID, parentID: snap.ParentID, forkOf: snap.ForkOf, status: StatusDetached,
		chatWorkspace: snap.ChatWorkspace,
		reviewer:      snap.ApprovalReviewer, mode: snap.PermissionMode, preset: PresetID(snap.Preset), createdAt: snap.CreatedAt, activeAt: snap.ActiveAt,
		model: snap.Model, effort: snap.Effort, stepLimit: snap.StepLimit, archivedAt: snap.ArchivedAt,
		seen: snap.Seen, endedAt: snap.EndedAt, lastTurnFailed: snap.LastTurnFailed, pinned: snap.Pinned, pinRevision: snap.PinRevision,
	}
	if snap.Worktree != nil {
		wt := *snap.Worktree
		s.worktree = &wt
	}
	switch snap.Status {
	case StatusRunning:
		s.status = StatusInterrupted
		s.interruption = Interruption{Reason: ExitServerRestart}
	case StatusInterrupted:
		s.status = StatusInterrupted
		s.interruption = snap.Interruption
		s.autoContinue = snap.AutoContinue
	}
	return s, nil
}

func validate(id SessionID, agent AgentKind, cwd string) error {
	switch {
	case id == "":
		return fmt.Errorf("%w: empty id", ErrInvalidSession)
	case !agent.Valid():
		return fmt.Errorf("%w: unknown agent %q", ErrInvalidSession, agent)
	case cwd == "":
		return fmt.Errorf("%w: empty cwd", ErrInvalidSession)
	}
	return nil
}

func (s *Session) ID() SessionID            { return s.id }
func (s *Session) Agent() AgentKind         { return s.agent }
func (s *Session) Cwd() string              { return s.cwd }
func (s *Session) Title() string            { return s.title }
func (s *Session) NativeID() string         { return s.nativeID }
func (s *Session) ParentID() SessionID      { return s.parentID }
func (s *Session) ForkOf() SessionID        { return s.forkOf }
func (s *Session) ChatWorkspace() SessionID { return s.chatWorkspace }

// SetChatWorkspace associates a session with its app-managed working folder.
func (s *Session) SetChatWorkspace(id SessionID) error {
	if id != "" && s.worktree != nil {
		return fmt.Errorf("%w: a chat cannot use a worktree", ErrInvalidSession)
	}
	s.chatWorkspace = id
	return nil
}
func (s *Session) AutoContinue() bool         { return s.autoContinue }
func (s *Session) Status() SessionStatus      { return s.status }
func (s *Session) Interruption() Interruption { return s.interruption }

// NeedsRuntime reports whether an agent process must be (re)started before
// the session can accept input.
func (s *Session) NeedsRuntime() bool { return !s.attached }

// TitleSource ranks who named a session: a later source beats an earlier one.
type TitleSource int

const (
	TitleNone TitleSource = iota
	// TitleMessage is the first message, the fallback until someone names it.
	TitleMessage
	// TitleAgent is a name the agent chose or a generated summary.
	TitleAgent
	// TitleUser is the owner's own name.
	TitleUser
)

// Name sets the title unless a higher source already did, reporting a change.
func (s *Session) Name(title string, src TitleSource) bool {
	if title == "" || src < s.titleSource || title == s.title {
		return false
	}
	s.title, s.titleSource = title, src
	return true
}

// Rename is the owner naming the session; a blank title clears it.
func (s *Session) Rename(title string) {
	if title == "" {
		s.title, s.titleSource = "", TitleNone
		return
	}
	s.title, s.titleSource = title, TitleUser
}

// RuntimeAttached records that an agent process is up for this session. The
// native id is fixed on first attach; a resumed process must report the same.
func (s *Session) RuntimeAttached(nativeID string) error {
	if s.attached || nativeID == "" {
		return fmt.Errorf("%w: attach (attached=%v, native=%q)", ErrInvalidTransition, s.attached, nativeID)
	}
	if s.nativeID != "" && s.nativeID != nativeID {
		return fmt.Errorf("%w: have %q, got %q", ErrNativeIDMismatch, s.nativeID, nativeID)
	}
	s.nativeID = nativeID
	s.attached = true
	s.status = StatusIdle
	s.interruption = Interruption{}
	s.autoContinue = false
	return nil
}

// RuntimeExited records that the agent process is gone.
func (s *Session) RuntimeExited(reason ExitReason) {
	if !s.attached {
		return
	}
	s.attached = false
	s.backgroundTasks = 0
	switch s.status {
	case StatusRunning:
		s.status = StatusInterrupted
		s.interruption = Interruption{Reason: reason}
	case StatusIdle:
		s.status = StatusDetached
	}
}

func (s *Session) TurnStarted() error {
	if !s.attached {
		return ErrNeedsRuntime
	}
	if s.status == StatusRunning {
		return fmt.Errorf("%w: turn already running", ErrInvalidTransition)
	}
	if err := s.Workable(); err != nil {
		return err
	}
	s.status = StatusRunning
	s.interruption = Interruption{}
	s.autoContinue = false
	return nil
}

func (s *Session) TurnCompleted() error {
	if s.status != StatusRunning {
		return fmt.Errorf("%w: complete turn in %s", ErrInvalidTransition, s.status)
	}
	s.status = StatusIdle
	return nil
}

// TurnInterrupted records an aborted turn while keeping its runtime attached.
func (s *Session) TurnInterrupted(reason ExitReason) error {
	if s.status != StatusRunning {
		return fmt.Errorf("%w: interrupt turn in %s", ErrInvalidTransition, s.status)
	}
	s.status = StatusInterrupted
	s.interruption = Interruption{Reason: reason}
	return nil
}

// InterruptedWithRequest notes that the interrupted turn was waiting for
// the owner on req when it was cut off; the first request stopped is the
// one named.
func (s *Session) InterruptedWithRequest(req *Request) {
	if s.status != StatusInterrupted {
		return
	}
	if !s.interruption.WithRequest {
		s.interruption.Request = req.Gist()
	}
	s.interruption.WithRequest = true
}

// QuotaExhausted marks the running turn as stopped by a subscription limit.
func (s *Session) QuotaExhausted(resetsAt time.Time) error {
	if s.status != StatusRunning {
		return fmt.Errorf("%w: quota in %s", ErrInvalidTransition, s.status)
	}
	s.status = StatusInterrupted
	s.interruption = Interruption{Reason: ExitQuota, ResumeAfter: resetsAt}
	return nil
}

// Continuable reports whether the conversation was cut off or put aside
// and can be picked up where it stopped.
func (s *Session) Continuable() bool {
	return s.nativeID != "" && (s.status == StatusInterrupted || s.status == StatusDetached)
}

// SetAutoContinue asks to resume a quota-interrupted turn once the limit
// resets. Turning it off is always allowed.
func (s *Session) SetAutoContinue(on bool) error {
	if on && (s.status != StatusInterrupted || s.interruption.Reason != ExitQuota || s.interruption.ResumeAfter.IsZero()) {
		return fmt.Errorf("%w: auto-continue in %s (%s)", ErrInvalidTransition, s.status, s.interruption.Reason)
	}
	s.autoContinue = on
	return nil
}

func (s *Session) Snapshot() SessionSnapshot {
	return SessionSnapshot{
		Pinned: s.pinned, PinRevision: s.pinRevision, ID: s.id, Agent: s.agent, Cwd: s.cwd, NativeID: s.nativeID, ParentID: s.parentID, ForkOf: s.forkOf,
		ChatWorkspace: s.chatWorkspace,
		Status:        s.status, Title: s.title, Interruption: s.interruption, AutoContinue: s.autoContinue,
		ApprovalReviewer: s.reviewer, PermissionMode: s.mode, CreatedAt: s.createdAt, ActiveAt: s.activeAt,
		Model: s.model, Effort: s.effort, StepLimit: s.stepLimit, Preset: string(s.preset), Worktree: s.Worktree(), ArchivedAt: s.archivedAt,
		Seen: s.seen, EndedAt: s.endedAt, LastTurnFailed: s.lastTurnFailed, BackgroundTasks: s.backgroundTasks, Goal: s.goal,
		Todos: append([]TodoItem(nil), s.todos...),
		Jobs:  cloneJobs(s.jobs),
	}
}

// Equal compares snapshots by value, the worktree's, goal's, todos' and jobs' included.
func (s SessionSnapshot) Equal(o SessionSnapshot) bool {
	if !equalRef(s.Worktree, o.Worktree) || !equalRef(s.Goal, o.Goal) || !todosEqual(s.Todos, o.Todos) || !jobsEqual(s.Jobs, o.Jobs) {
		return false
	}
	return s.Pinned == o.Pinned && s.PinRevision == o.PinRevision && s.ID == o.ID && s.Agent == o.Agent &&
		s.Cwd == o.Cwd && s.NativeID == o.NativeID && s.ParentID == o.ParentID && s.ForkOf == o.ForkOf &&
		s.ChatWorkspace == o.ChatWorkspace && s.Status == o.Status && s.Title == o.Title &&
		s.Interruption == o.Interruption && s.AutoContinue == o.AutoContinue &&
		s.ApprovalReviewer == o.ApprovalReviewer && s.PermissionMode == o.PermissionMode &&
		s.CreatedAt.Equal(o.CreatedAt) && s.ActiveAt.Equal(o.ActiveAt) &&
		s.Model == o.Model && s.Effort == o.Effort && s.StepLimit == o.StepLimit && s.Preset == o.Preset &&
		s.ArchivedAt.Equal(o.ArchivedAt) && s.Seen == o.Seen && s.EndedAt.Equal(o.EndedAt) &&
		s.LastTurnFailed == o.LastTurnFailed && s.BackgroundTasks == o.BackgroundTasks
}

func todosEqual(a, b []TodoItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func jobsEqual(a, b []Job) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !equalRef(a[i].ExitCode, b[i].ExitCode) {
			return false
		}
		ca, cb := a[i], b[i]
		ca.ExitCode, cb.ExitCode = nil, nil
		if ca.ID != cb.ID || ca.Kind != cb.Kind || ca.Label != cb.Label || ca.Status != cb.Status ||
			ca.Detail != cb.Detail || !ca.StartedAt.Equal(cb.StartedAt) || !ca.FinishedAt.Equal(cb.FinishedAt) ||
			ca.OutputBytes != cb.OutputBytes || ca.DroppedBytes != cb.DroppedBytes {
			return false
		}
	}
	return true
}

func cloneJobs(jobs []Job) []Job {
	if len(jobs) == 0 {
		return nil
	}
	out := make([]Job, len(jobs))
	for i, j := range jobs {
		out[i] = j
		if j.ExitCode != nil {
			code := *j.ExitCode
			out[i].ExitCode = &code
		}
	}
	return out
}

// equalRef compares what two pointers point at; nil only equals nil.
func equalRef[T comparable](a, b *T) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// SetGoal records the runtime's report of the session goal; nil clears it.
func (s *Session) SetGoal(goal *Goal) {
	if goal != nil {
		c := *goal
		goal = &c
	}
	s.goal = goal
}

// SetBackgroundTasks records the runtime's live background task count.
func (s *Session) SetBackgroundTasks(n int) { s.backgroundTasks = n }

// SetTodos records the runtime's live todo list.
func (s *Session) SetTodos(todos []TodoItem) {
	if len(todos) == 0 {
		s.todos = nil
		return
	}
	s.todos = append([]TodoItem(nil), todos...)
}

// SetJobs records the runtime's live background jobs.
func (s *Session) SetJobs(jobs []Job) {
	s.jobs = cloneJobs(jobs)
}

// Model returns the chosen model and reasoning effort.
func (s *Session) Model() (model, effort string) { return s.model, s.effort }

// SetModel chooses the model and reasoning effort; empty values defer to
// the agent's configuration. Values are agent-specific names, so only
// their shape is checked.
func (s *Session) SetModel(model, effort string) error {
	if err := ValidateModelChoice(s.agent, model, effort); err != nil {
		return err
	}
	s.model, s.effort = model, effort
	return nil
}

func ValidateStepLimit(limit int) error {
	if limit < 0 || limit > 1000 {
		return fmt.Errorf("%w: step limit must be 0 or 1..1000", ErrInvalidModel)
	}
	return nil
}

func (s *Session) SetStepLimit(limit int) error {
	if err := ValidateStepLimit(limit); err != nil {
		return err
	}
	s.stepLimit = limit
	return nil
}

// ValidateModelChoice checks the shape of agent-specific model and effort IDs.
func ValidateModelChoice(agent AgentKind, model, effort string) error {
	limit := 100
	if agent == AgentOpenCode {
		limit = 512
	}
	for _, v := range []string{model, effort} {
		if len(v) > limit || strings.ContainsFunc(v, unicode.IsSpace) {
			return fmt.Errorf("%w: %q", ErrInvalidModel, v)
		}
	}
	return nil
}

// Touch records activity at now; the first touch is the creation time.
func (s *Session) Touch(now time.Time) {
	if s.createdAt.IsZero() {
		s.createdAt = now
	}
	s.activeAt = now
}

func (s *Session) ApprovalReviewer() ApprovalReviewer { return s.reviewer }

// SetApprovalReviewer changes who reviews approval requests from now on.
func (s *Session) SetApprovalReviewer(r ApprovalReviewer) error {
	if !r.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidReviewer, r)
	}
	s.reviewer = r
	return nil
}

// Archive puts the session away from the list at the given time. It keeps
// working when opened; archiving again keeps the first time.
func (s *Session) Archive(at time.Time) error {
	if at.IsZero() {
		return fmt.Errorf("%w: archive without a time", ErrInvalidTransition)
	}
	if s.archivedAt.IsZero() {
		s.archivedAt = at.UTC()
	}
	return nil
}

// Unarchive brings the session back to the list.
func (s *Session) Unarchive() { s.archivedAt = time.Time{} }

// Archived reports whether the session is put away from the list.
func (s *Session) Archived() bool { return !s.archivedAt.IsZero() }

// Deletable refuses deletion while a turn runs: the agent is still writing
// the conversation that would be deleted.
func (s *Session) Deletable() error {
	if s.status == StatusRunning {
		return ErrSessionBusy
	}
	return nil
}

func (s *Session) SetPinned(on bool) { s.pinned = on; s.pinRevision++ }

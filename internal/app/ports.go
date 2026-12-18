// Package app holds use cases and the ports they depend on.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// DefaultContextWindow stands in for a model whose catalog gives none.
const DefaultContextWindow = 64000

var ErrSessionNotFound = errors.New("session not found")
var ErrRequestNotFound = errors.New("request not found")
var ErrFileNotFound = errors.New("file not found")
var ErrWorkspaceFileTooLarge = errors.New("file exceeds the attachment size limit")
var ErrAccountsUnsupported = errors.New("agent account management is not supported")
var ErrQuotasUnsupported = errors.New("agent quota lookup is not supported")
var ErrAutoReviewOwnsSession = fmt.Errorf("%w: auto-review is using this session", domain.ErrSessionBusy)

// SessionReferenceSummary describes one referenced session included in a message context.
type SessionReferenceSummary struct {
	SessionID          domain.SessionID `json:"sessionId"`
	Label              string           `json:"label"`
	Cwd                string           `json:"cwd,omitempty"`
	CapturedThroughSeq domain.Seq       `json:"capturedThroughSeq"`
	OmittedMessages    int              `json:"omittedMessages"`
	OmittedBytes       int              `json:"omittedBytes"`
	Truncated          bool             `json:"truncated"`
}

// SessionReferenceContext carries resolved session reference text and metadata.
type SessionReferenceContext struct {
	PromptBlock string                    `json:"-"`
	Sources     []SessionReferenceSummary `json:"sources"`
}

// SessionReferenceResolver resolves @[Title](chamber-session:...) references for a session.
type SessionReferenceResolver interface {
	Resolve(ctx context.Context, current domain.SessionID, refs []domain.SessionRef) (SessionReferenceContext, error)
}

// ErrNoActiveTurn is returned by AgentRuntime.Steer when the agent has no
// running turn to add the input to (for example, the turn just ended).
var ErrNoActiveTurn = errors.New("no running turn to steer")

// ErrModelsUnsupported is returned when no model catalog is configured.
var ErrModelsUnsupported = errors.New("agent model listing is not supported")

// AccountInfo describes the agent's login state.
type AccountInfo struct {
	Agent    domain.AgentKind `json:"agent"`
	LoggedIn bool             `json:"loggedIn"`
	AuthMode string           `json:"authMode,omitempty"`
	Email    string           `json:"email,omitempty"`
	Plan     string           `json:"plan,omitempty"`
	// CLIMissing says the agent's CLI is not installed, so its login
	// could not be asked.
	CLIMissing bool     `json:"cliMissing,omitempty"`
	Providers  []string `json:"providers,omitempty"`
}

// LoginChallenge is a device-code login prompt shown to the user.
type LoginChallenge struct {
	LoginID  string `json:"loginId"`
	UserCode string `json:"userCode"`
	URL      string `json:"url"`
}

// OAuthGrant is what an issued OAuth token stands for.
type OAuthGrant struct {
	Client   string
	Resource string
	Expires  time.Time
}

// OAuthTokens keeps issued OAuth tokens across restarts, under a key made
// from the token's hash, never the token itself.
type OAuthTokens interface {
	PutToken(ctx context.Context, key string, g OAuthGrant) error
	Token(ctx context.Context, key string) (OAuthGrant, bool, error)
	// TakeToken removes the token and returns what it stood for.
	TakeToken(ctx context.Context, key string) (OAuthGrant, bool, error)
	DeleteTokensExpiredBy(ctx context.Context, t time.Time) error
	// LinkedClients lists the clients holding a token live at now.
	LinkedClients(ctx context.Context, now time.Time) ([]string, error)
	// DeleteClientTokens removes every token issued to client.
	DeleteClientTokens(ctx context.Context, client string) error

	// Client registrations are kept beside the tokens.
	PutClient(ctx context.Context, c OAuthClient) error
	Client(ctx context.Context, id string) (OAuthClient, bool, error)
	DeleteClient(ctx context.Context, id string) error
	ListClients(ctx context.Context) ([]OAuthClient, error)
}

// OAuthClient is a client that registered itself.
type OAuthClient struct {
	ID           string
	Name         string
	RedirectURIs []string
	Created      time.Time
}

// QuotaRepo caches the latest quota snapshot per agent.
type QuotaRepo interface {
	SaveQuota(ctx context.Context, q domain.QuotaSnapshot) error
	GetQuota(ctx context.Context, agent domain.AgentKind) (domain.QuotaSnapshot, bool, error)
	ListQuotas(ctx context.Context) ([]domain.QuotaSnapshot, error)
}

// QuotaProvider fetches live rate limits for an agent on demand.
type QuotaProvider interface {
	RateLimits(ctx context.Context, agent domain.AgentKind) (domain.QuotaSnapshot, error)
}

// AccountManager reports and starts agent logins.
type AccountManager interface {
	Account(ctx context.Context, agent domain.AgentKind) (AccountInfo, error)
	StartLogin(ctx context.Context, agent domain.AgentKind) (LoginChallenge, error)
}

// SessionLookup reads a single session snapshot by id.
type SessionLookup interface {
	Get(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
}

// SessionRepo persists session snapshots.
type SessionRepo interface {
	Save(ctx context.Context, s domain.SessionSnapshot) error
	Get(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	List(ctx context.Context) ([]domain.SessionSnapshot, error)
}

// StartRequest describes the agent process to launch for a session.
type StartRequest struct {
	SessionID domain.SessionID
	Agent     domain.AgentKind
	// Cwd is the working directory the agent runs in.
	Cwd           string
	ChatWorkspace domain.SessionID
	// WorktreeRepo identifies the repository that owns a managed worktree.
	WorktreeRepo string
	// NativeID resumes an existing agent conversation when non-empty.
	NativeID string
	// Fork branches off a resumed conversation into a new one.
	Fork bool
	// ForkOf identifies the source app session for session-owned files.
	ForkOf                domain.SessionID
	ForkOfficeAttachments []string
	// Model overrides the agent's default model when non-empty.
	Model string
	// Effort overrides the agent's reasoning effort when non-empty.
	Effort string
	// StepLimit overrides the global Native turn step limit when > 0.
	StepLimit int
	// PermissionMode selects the agent's approval behaviour when non-empty.
	PermissionMode string
	// Passive attaches to an already-running agent thread (a subagent spawned
	// by the agent itself) without starting or resuming it.
	Passive bool
	// ApprovalReviewer chooses who reviews approval requests; empty keeps
	// the agent's own configuration. Agents without the notion ignore it.
	ApprovalReviewer domain.ApprovalReviewer
	// PresetID is the Native preset selected by the session (empty restores
	// standard behaviour).
	PresetID string
	// Preset is the resolved preset passed to the Native factory.
	Preset domain.AgentPreset
}

// ApprovalReviewerSetter is implemented by runtimes that can change the
// approval reviewer while running; others pick it up on their next start.
type ApprovalReviewerSetter interface {
	SetApprovalReviewer(ctx context.Context, r domain.ApprovalReviewer) error
}

// AgentRuntime is one running agent conversation. Events are normalized
// domain events; the channel is closed when the process exits.
type AgentRuntime interface {
	// NativeID is the agent's own session/thread id.
	NativeID() string
	// Events streams normalized events until the process exits.
	Events() <-chan domain.Event
	// Send delivers a user message to the agent as the given turn.
	Send(ctx context.Context, turn domain.TurnID, text string) error
	// Steer appends input to the active turn without starting a new one.
	Steer(ctx context.Context, text string) error
	// Interrupt stops the current turn without killing the process.
	Interrupt(ctx context.Context) error
	// StopTask stops a background subagent task by its native id.
	StopTask(ctx context.Context, taskID string) error
	// Respond answers a pending blocking request (permission or question).
	Respond(ctx context.Context, requestID domain.RequestID, answer RequestAnswer) error
	// Close terminates the process and closes Events.
	Close() error
}

// RequestAnswer is the user's decision on a pending request.
type RequestAnswer struct {
	// Allow grants the request; false denies it.
	Allow bool
	// Message is the denial reason.
	Message string
	// AllowForSession applies the agent's suggested permission rules so the
	// same tool is not asked again.
	AllowForSession bool
	// Answers maps a question's text to the selected option label(s).
	Answers map[string][]string
	// Content is the form data an accepted MCP elicitation returns.
	Content json.RawMessage
}

// Titler summarizes a conversation into a short name, for agents that do
// not name their sessions themselves.
type Titler interface {
	Title(ctx context.Context, firstMessage, reply string) (string, error)
}

// RuntimeFactory starts agent processes.
type RuntimeFactory interface {
	Start(ctx context.Context, req StartRequest) (AgentRuntime, error)
}

// EventBus assigns sequence numbers, buffers and fans out normalized events.
type EventBus interface {
	// Publish buffers the event for replay and delivers it to subscribers,
	// returning the event with its per-session Seq assigned.
	Publish(ev domain.Event) domain.Event
}

// EventLog persists the per-session event stream so history survives
// restarts and can be searched.
type EventLog interface {
	Append(ctx context.Context, ev domain.Event) error
	// History returns events with Seq > since, in order.
	History(ctx context.Context, session domain.SessionID, since domain.Seq) ([]domain.Event, error)
	// Requests returns the session's request.opened/resolved events, in order.
	Requests(ctx context.Context, session domain.SessionID) ([]domain.Event, error)
	// LastSeq is the highest stored Seq for a session, 0 when none.
	LastSeq(ctx context.Context, session domain.SessionID) (domain.Seq, error)
}

// HistoryPage is a bounded replay window. Before is the exclusive cursor for
// the preceding page; seed events may precede it to complete items at the edge.
type HistoryPage struct {
	Events  []domain.Event `json:"events"`
	Before  domain.Seq     `json:"before"`
	HasMore bool           `json:"hasMore"`
	LastSeq domain.Seq     `json:"lastSeq"`
}

type HistoryPager interface {
	HistoryPage(ctx context.Context, session domain.SessionID, before domain.Seq, limit int) (HistoryPage, error)
}

// SearchHit is one session whose messages match a search.
type SearchHit struct {
	SessionID domain.SessionID `json:"sessionId"`
	ItemID    domain.ItemID    `json:"itemId"`
	// Snippet is the matching text with matches wrapped in [[ and ]].
	Snippet string          `json:"snippet"`
	Matches int             `json:"matches"`
	Kind    domain.ItemKind `json:"kind,omitempty"`
	Seq     domain.Seq      `json:"seq,omitempty"`
}

// MessageSearch finds sessions by the text of their messages.
type MessageSearch interface {
	Search(ctx context.Context, query string, limit int) ([]SearchHit, error)
}

// ErrRestartRequired is returned by a ModelSetter that can only apply the
// choice to a new agent process.
var ErrRestartRequired = errors.New("model change needs an agent restart")

// ErrModelReplayStale indicates cached provider replay belongs to a different credential/model.
var ErrModelReplayStale = errors.New("model replay belongs to a different endpoint, model or account")

// ModelSetter is implemented by runtimes that can switch the model (and
// reasoning effort) of a live conversation.
type ModelSetter interface {
	SetModel(ctx context.Context, model, effort string) error
}

// ModelInfo describes one model an agent offers.
type ModelInfo struct {
	Stale            bool      `json:"stale,omitempty"`
	CatalogUpdatedAt time.Time `json:"catalogUpdatedAt,omitzero"`
	ContextWindow    int       `json:"contextWindow,omitempty"`
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description,omitempty"`
	Provider         string    `json:"provider,omitempty"`
	// Images describes image input support when the catalog knows it.
	Images *bool `json:"images,omitempty"`
	// StructuredOutput marks models that support a JSON schema for text output.
	StructuredOutput bool `json:"structuredOutput,omitempty"`
	// Efforts are the reasoning efforts the model accepts, if any.
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
	// Default marks the model the agent uses when none is chosen.
	Default bool `json:"default,omitempty"`
}

// ModelCatalog lists the models an agent offers.
type ModelCatalog interface {
	Models(ctx context.Context, agent domain.AgentKind) ([]ModelInfo, error)
}

// FolderModelCatalog includes project-local configuration in model discovery.
type FolderModelCatalog interface {
	ModelsInFolder(ctx context.Context, agent domain.AgentKind, cwd string) ([]ModelInfo, error)
}

// RefreshableModelCatalog bypasses the normal catalog TTL on explicit request.
type RefreshableModelCatalog interface {
	RefreshModels(context.Context, domain.AgentKind) ([]ModelInfo, error)
}

// RuntimeSettings reports concrete defaults selected during attachment.
type RuntimeSettings interface {
	SelectedSettings() (model, effort, permissionMode string)
}

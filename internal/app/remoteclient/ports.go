package remoteclient

import (
	"context"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// TransportStatus summarizes the live connection between chamber and go-chamber.
type TransportStatus struct {
	Mode          TransportMode
	Active        string // "webrtc", "http", "connecting", "reconnecting", "disconnected"
	Route         string // "direct", "relay", "http", "unknown"
	Protocol      string // "udp", "tcp", "ws", ""
	SignalingUsed string // "direct", "rendezvous", ""
	RTT           time.Duration
	LastError     string
	Connected     bool
}

// StreamEvent is delivered from the live transport event channel to the UI.
type StreamEvent struct {
	Event          *domain.Event
	Status         *TransportStatus
	ServerVersion  string
	Lagged         bool
	ResyncRequired bool
}

// CreateSessionParams holds options for creating a new remote session.
type CreateSessionParams struct {
	Agent          domain.AgentKind
	Cwd            string
	Model          string
	Effort         string
	PermissionMode string
}

// HistoryPage is one paginated slice of historical events for a session.
type HistoryPage struct {
	Events  []domain.Event `json:"events"`
	HasMore bool           `json:"hasMore"`
}

// ConfigStore persists client configuration and navigation state.
type ConfigStore interface {
	LoadConfig() (Config, error)
	SaveConfig(Config) error
	LoadState() (LocalState, error)
	SaveState(LocalState) error
	ResolveToken(ServerProfile) (string, error)
}

// Backend is the consumer-side interface to a connected remote go-chamber server.
type Backend interface {
	Health(ctx context.Context) error
	ListFolders(ctx context.Context, dir string, hidden bool) (app.FolderListing, error)
	ListSessions(ctx context.Context) ([]domain.SessionSnapshot, error)
	GetSession(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	CreateSession(ctx context.Context, params CreateSessionParams) (domain.SessionSnapshot, error)
	SessionEventsPage(ctx context.Context, id domain.SessionID, before domain.Seq, limit int) (HistoryPage, error)
	SessionEventsSince(ctx context.Context, id domain.SessionID, since domain.Seq) ([]domain.Event, error)
	SendMessage(ctx context.Context, id domain.SessionID, text string) error
	Steer(ctx context.Context, id domain.SessionID, text string) error
	Interrupt(ctx context.Context, id domain.SessionID) error
	Continue(ctx context.Context, id domain.SessionID) error
	Fork(ctx context.Context, id domain.SessionID) (domain.SessionSnapshot, error)
	SetModel(ctx context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error)
	SetPermissionMode(ctx context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error)
	ListModels(ctx context.Context, agent domain.AgentKind, cwd string) ([]app.ModelInfo, error)
	PendingRequests(ctx context.Context) ([]domain.Request, error)
	RespondRequest(ctx context.Context, id domain.SessionID, reqID domain.RequestID, answer app.RequestAnswer) error
	CompleteFiles(ctx context.Context, id domain.SessionID, query string) ([]app.FileMatch, error)
	ListCommands(ctx context.Context, id domain.SessionID) ([]app.Command, error)
	ListQuotas(ctx context.Context) ([]domain.QuotaSnapshot, error)
	SetSubscribedSession(id domain.SessionID)
	Events() <-chan StreamEvent
	Status() TransportStatus
	SetTransportMode(ctx context.Context, mode TransportMode) error
	Reconnect(ctx context.Context) error
	Close() error
}

// Dialer connects to a configured server profile.
type Dialer interface {
	Connect(ctx context.Context, profile ServerProfile, token string) (Backend, error)
}

// Package wire is the published language of the HTTP API: the bodies clients
// send, the responses and frames they receive beyond the domain entities, and
// the protocol constants. The HTTP adapter speaks it; clients outside this
// module (the web UI, the native desktop client) are checked against the
// goldens in testdata, which a test regenerates from these types.
package wire

import (
	"encoding/json"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// ProtocolVersion grows when the API changes in a way an older client could
// misread. A client built for another version warns instead of guessing.
const ProtocolVersion = 1

// StatusLagged closes an event socket whose reader fell behind; the client
// reconnects and fetches what it missed over HTTP.
const StatusLagged = 4001

// Response headers of GET /api/terminals.
const (
	HeaderTerminalProtocol = "X-Go-Chamber-Terminal-Protocol"
	// HeaderRun changes with every server start; shells do not outlive it.
	HeaderRun = "X-Go-Chamber-Run"
)

// Codes tell apart refusals that share a status, for a client to act on.
const (
	CodeFolderGone       = "folder_gone"
	CodeCLIMissing       = "cli_missing"
	CodeBranchExists     = "branch_exists"
	CodeBranchCheckedOut = "branch_checked_out"
	CodeNoBranch         = "no_branch"
)

// Response DTOs owned by use cases, published under this package's name.
type (
	HistoryPage         = app.HistoryPage
	SearchHit           = app.SearchHit
	ModelInfo           = app.ModelInfo
	AccountInfo         = app.AccountInfo
	LoginChallenge      = app.LoginChallenge
	FolderListing       = app.FolderListing
	Command             = app.Command
	FileMatch           = app.FileMatch
	ExternalSession     = app.ExternalSession
	CLIStatus           = app.CLIStatus
	Changes             = app.Changes
	TerminalHistoryPage = app.TerminalHistoryPage
)

// Health answers GET /api/health.
type Health struct {
	Status   string `json:"status"`
	Protocol int    `json:"protocol"`
}

// ErrorBody is the body of every refusal.
type ErrorBody struct {
	Error string `json:"error"`
	// Code is one of the Code constants when the status alone is ambiguous.
	Code string `json:"code,omitempty"`
}

// ImageUpload answers POST /api/sessions/{id}/images; ID goes into
// SendMessage.Images.
type ImageUpload struct {
	ID       string `json:"id"`
	MimeType string `json:"mimeType"`
}

// PushKey answers GET /api/push/key with the VAPID public key.
type PushKey struct {
	Key string `json:"key"`
}

// Diff answers GET /api/sessions/{id}/changes/diff.
type Diff struct {
	Diff string `json:"diff"`
}

// UnmergedResponse answers GET /api/sessions/{id}/unmerged; Unmerged is nil
// when nothing waits to be merged.
type UnmergedResponse struct {
	Unmerged *app.Unmerged `json:"unmerged"`
}

// ServerVersionFrame opens every event socket. Version identifies the build
// and changes with it; Protocol is ProtocolVersion.
type ServerVersionFrame struct {
	Type     string `json:"type"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

// FrameServerVersion and FramePresence are the Type of the non-event frames
// on the event socket.
const (
	FrameServerVersion = "server.version"
	FramePresence      = "presence"
)

// PresenceFrame travels both ways on the event socket. A client says what it
// shows and whether it is visible and focused; the server says which client
// the owner was at last (Active).
type PresenceFrame struct {
	Type    string           `json:"type"`
	Client  string           `json:"client,omitempty"`
	Session domain.SessionID `json:"session,omitempty"`
	Visible bool             `json:"visible,omitempty"`
	Focused bool             `json:"focused,omitempty"`
	Active  *string          `json:"active,omitempty"`
}

// TerminalControl is a text frame on a v1 terminal socket: a resize from the
// client, or ready/resync from the server. Binary frames carry the bytes.
type TerminalControl struct {
	Type string `json:"type"`
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
}

// TerminalExit is the last text frame on a terminal socket.
type TerminalExit struct {
	Type string `json:"type"`
	Code int    `json:"code"`
}

// CreateSession is the body of POST /api/sessions.
type CreateSession struct {
	Agent          domain.AgentKind `json:"agent"`
	Cwd            string           `json:"cwd"`
	Model          string           `json:"model"`
	Effort         string           `json:"effort"`
	PermissionMode string           `json:"permissionMode"`
}

// SendMessage is the body of POST /api/sessions/{id}/messages.
type SendMessage struct {
	Text string `json:"text"`
	// Images are ids returned by ImageUpload.
	Images []string `json:"images"`
}

// Steer is the body of POST /api/sessions/{id}/steer.
type Steer struct {
	Text string `json:"text"`
}

// SetModel is the body of POST /api/sessions/{id}/model.
type SetModel struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// SetPermissionMode is the body of POST /api/sessions/{id}/permission-mode.
type SetPermissionMode struct {
	Mode string `json:"mode"`
}

// SetApprovalReviewer is the body of POST /api/sessions/{id}/approval-reviewer.
type SetApprovalReviewer struct {
	Reviewer domain.ApprovalReviewer `json:"reviewer"`
}

// SetAutoContinue is the body of POST /api/sessions/{id}/auto-continue.
type SetAutoContinue struct {
	On bool `json:"on"`
}

// Fork is the optional body of POST /api/sessions/{id}/fork; an empty Agent
// keeps the session's own.
type Fork struct {
	Agent domain.AgentKind `json:"agent"`
}

// Behaviors of RespondRequest.
const (
	BehaviorAllow = "allow"
	BehaviorDeny  = "deny"
)

// RespondRequest is the body of POST /api/sessions/{id}/requests/{requestId}.
type RespondRequest struct {
	Behavior        string              `json:"behavior"`
	Message         string              `json:"message"`
	AllowForSession bool                `json:"allowForSession"`
	Answers         map[string][]string `json:"answers"`
	Content         json.RawMessage     `json:"content"`
}

// ImportHistory is the body of POST /api/history/import.
type ImportHistory struct {
	Agent    domain.AgentKind `json:"agent"`
	NativeID string           `json:"nativeId"`
}

// CreateWorktree is the body of POST /api/worktrees.
type CreateWorktree struct {
	Agent          domain.AgentKind `json:"agent"`
	Cwd            string           `json:"cwd"`
	Branch         string           `json:"branch"`
	Model          string           `json:"model"`
	Effort         string           `json:"effort"`
	PermissionMode string           `json:"permissionMode"`
	// Continue checks out the existing branch instead of making one.
	Continue bool `json:"continue"`
}

// OpenTerminal is the body of POST /api/terminals.
type OpenTerminal struct {
	Cwd       string           `json:"cwd"`
	SessionID domain.SessionID `json:"sessionId"`
	Cols      uint16           `json:"cols"`
	Rows      uint16           `json:"rows"`
}

// SetTitle is the body of POST /api/sessions/{id}/title and
// /api/terminals/{id}/title.
type SetTitle struct {
	Title string `json:"title"`
}

// SetPinned is the body of POST /api/sessions/{id}/pin; Pinned is required.
type SetPinned struct {
	Pinned *bool `json:"pinned"`
}

// MarkSeen is the body of POST /api/sessions/{id}/seen: the last item the owner
// looked at.
type MarkSeen struct {
	Item domain.ItemID `json:"item"`
}

// PushUnsubscribe is the body of DELETE /api/push/subscriptions.
type PushUnsubscribe struct {
	Endpoint string `json:"endpoint"`
}

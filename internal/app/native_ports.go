package app

import (
	"context"
	"errors"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// ErrJobNotFound is returned when a referenced background job does not exist.
var (
	ErrJobNotFound       = errors.New("job not found")
	ErrPresetUnsupported = domain.ErrPresetUnsupported
	ErrPresetNotFound    = errors.New("agent preset not found")
)

// GoalCommand describes a user- or tool-initiated change to a Native session goal.
type GoalCommand struct {
	Kind        string `json:"action"`
	Objective   string `json:"objective,omitempty"`
	Budget      int64  `json:"tokenBudget,omitempty"`
	Draft       string `json:"-"`
	ExtraOffice string `json:"-"`
	SavedPlan   bool   `json:"-"`
}

// NewGoal builds a domain.Goal honoring SavedPlan when starting a goal.
func (command GoalCommand) NewGoal(objective string) (*domain.Goal, error) {
	if command.SavedPlan {
		return domain.NewSavedPlanGoal(objective)
	}
	return domain.NewGoal(objective)
}

// NativeTools is the toolset exposed to a Native model runtime.
type NativeTools interface {
	Definitions() []domain.ModelTool
	NeedsApproval(domain.ModelToolCall) bool
	Execute(context.Context, domain.ModelToolCall) (string, error)
}

// NativeImageExecutor is an optional capability for NativeTools that can
// return an attached image alongside a tool's text output (read_image).
type NativeImageExecutor interface {
	ExecuteImage(ctx context.Context, call domain.ModelToolCall) (string, domain.ModelImage, error)
}

// NativeToolTimeouts is an optional capability for NativeTools that declare
// cooperative per-tool timeouts.
type NativeToolTimeouts interface {
	ToolTimeout(domain.ModelToolCall) time.Duration
}

// NativeReadOnlyShell executes a read-only shell command for a Native runtime.
type NativeReadOnlyShell func(context.Context, domain.ModelToolCall) (string, error)

// CloneToolCall returns a defensive copy of call with a cloned Arguments buffer.
func CloneToolCall(call domain.ModelToolCall) domain.ModelToolCall {
	call.Arguments = append([]byte(nil), call.Arguments...)
	return call
}

// ResolvedNativeChoice carries the effective model, effort, and step limit for a Native session.
type ResolvedNativeChoice struct {
	Model     string
	Effort    string
	StepLimit int
}

// NativeModelResolver resolves default Native model settings for a new session or chat.
type NativeModelResolver interface {
	ResolveForNewSession(ctx context.Context, cwd string, isChat bool, current ResolvedNativeChoice, role string) (ResolvedNativeChoice, error)
}

// NativeJobKiller cancels a running background job owned by a session.
type NativeJobKiller interface {
	Kill(owner domain.SessionID, jobID, reason string, byModel bool) (domain.Job, error)
}

// PresetResolver validates and loads Native agent presets for a directory or session.
type PresetResolver interface {
	ResolveAt(ctx context.Context, cwd, id string) (domain.AgentPreset, error)
	ResolveFor(ctx context.Context, session domain.SessionSnapshot, id string) (domain.AgentPreset, error)
}

// HandoffSourceReader reads a single message item from a session for handoffs or notes.
type HandoffSourceReader interface {
	HandoffItem(ctx context.Context, session domain.SessionID, item domain.ItemID) (*domain.Item, error)
}

// ExtensionCommandProvider supplies extra slash commands (global + preset) for a Native session.
type ExtensionCommandProvider interface {
	CommandsForSession(ctx context.Context, session domain.SessionSnapshot) ([]Command, func(string, ...any))
}

package domain

import (
	"fmt"
	"strings"
	"time"
)

// Seq is a monotonic per-session event sequence number used for replay.
type Seq int64

// EventType tags an entry of the normalized session event log.
type EventType string

const (
	EventSessionState EventType = "session.state"
	// EventSessionRemoved tells clients a session was deleted.
	EventSessionRemoved EventType = "session.removed"
	// EventMultiRunMembership invalidates the session list's comparison membership.
	EventMultiRunMembership EventType = "session.multi-run"
	EventTurnStarted        EventType = "turn.started"
	EventTurnEnded          EventType = "turn.ended"
	EventItemUpdated        EventType = "item.updated"
	EventTextDelta          EventType = "text.delta"
	EventRequestOpened      EventType = "request.opened"
	EventRequestResolved    EventType = "request.resolved"
	EventSubagentSpawned    EventType = "subagent.spawned"
	EventQuota              EventType = "quota"
	EventUsage              EventType = "usage"
	// EventTitle carries a name the agent chose for the session; the manager
	// applies it and clients only see the resulting session state.
	EventTitle EventType = "session.title"
	// EventBackgroundWork reports the runtime's current background task count.
	EventBackgroundWork EventType = "background.work"
	// EventGoal reports the session's goal after it changed; no goal means
	// it was cleared.
	EventGoal EventType = "goal"
	// EventTodo reports the session's todo list after it changed.
	EventTodo EventType = "todo"
	// EventJobs reports the session's live background jobs.
	EventJobs EventType = "jobs"
	// EventAutoReviewFinished reports the result of the entire automated review.
	EventAutoReviewFinished  EventType = "review.finished"
	EventAutoReviewStarted   EventType = "review.started"
	EventMessageQueueChanged EventType = "session.queue"
	// EventTeamTask reports a mutation on the shared task board of a Native tree.
	EventTeamTask EventType = "team.task"
)

// Event is one entry in a session's append-only event log. Seq is assigned
// by the session manager, not by agent adapters.
type Event struct {
	Seq             Seq               `json:"seq"`
	SessionID       SessionID         `json:"sessionId"`
	Type            EventType         `json:"type"`
	At              time.Time         `json:"at,omitzero"`
	Session         *SessionSnapshot  `json:"session,omitempty"`
	Item            *Item             `json:"item,omitempty"`
	Delta           *Delta            `json:"delta,omitempty"`
	Request         *Request          `json:"request,omitempty"`
	Result          *TurnResult       `json:"result,omitempty"`
	Subagent        *SubagentSpawn    `json:"subagent,omitempty"`
	Quota           *QuotaSnapshot    `json:"quota,omitempty"`
	Usage           *Usage            `json:"usage,omitempty"`
	Title           string            `json:"title,omitempty"`
	BackgroundCount *int              `json:"backgroundCount,omitempty"`
	Goal            *Goal             `json:"goal,omitempty"`
	Todos           []TodoItem        `json:"todos,omitempty"`
	Jobs            []Job             `json:"jobs,omitempty"`
	Review          *AutoReviewNotice `json:"review,omitempty"`
	TeamTask        *TeamTask         `json:"teamTask,omitempty"`
}

type AutoReviewNotice struct {
	SourceID SessionID `json:"sourceId"`
	Status   string    `json:"status"`
}

// SubagentSpawn tells the manager to create a child session for a subagent
// thread the agent started on its own.
type SubagentSpawn struct {
	ThreadID string `json:"threadId"`
	Title    string `json:"title,omitempty"`
}

// TurnResult summarizes a finished turn.
type TurnResult struct {
	InterruptionReason ExitReason      `json:"interruptionReason,omitempty"`
	Text               string          `json:"text,omitempty"`
	IsError            bool            `json:"isError,omitempty"`
	Error              string          `json:"error,omitempty"`
	CostUSD            float64         `json:"costUsd,omitempty"`
	InputTokens        int64           `json:"inputTokens,omitempty"`
	OutputTokens       int64           `json:"outputTokens,omitempty"`
	PermissionDenials  int             `json:"permissionDenials,omitempty"`
	Goal               *GoalTurnResult `json:"goal,omitempty"`
	// Stopped is set when the owner stopped the turn.
	Stopped bool `json:"stopped,omitempty"`
	// AutoReview suppresses ordinary turn notifications while the review is running.
	AutoReview bool `json:"autoReview,omitempty"`
}

// Valid checks the event envelope and its payload.
func (e Event) Valid() error {
	if e.SessionID == "" {
		return fmt.Errorf("%w: empty session", ErrInvalidEvent)
	}
	switch e.Type {
	case EventSessionState:
		if e.Session == nil {
			return fmt.Errorf("%w: %s without snapshot", ErrInvalidEvent, e.Type)
		}
	case EventItemUpdated:
		if e.Item == nil {
			return fmt.Errorf("%w: %s without item", ErrInvalidEvent, e.Type)
		}
	case EventTextDelta:
		if e.Delta == nil {
			return fmt.Errorf("%w: %s without delta", ErrInvalidEvent, e.Type)
		}
		if err := e.Delta.Valid(); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidEvent, err)
		}
	case EventRequestOpened, EventRequestResolved:
		if e.Request == nil {
			return fmt.Errorf("%w: %s without request", ErrInvalidEvent, e.Type)
		}
		if err := e.Request.Validate(); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidEvent, err)
		}
	case EventTitle:
		if strings.TrimSpace(e.Title) == "" {
			return fmt.Errorf("%w: %s without title", ErrInvalidEvent, e.Type)
		}
	case EventQuota:
		if e.Quota == nil {
			return fmt.Errorf("%w: %s without snapshot", ErrInvalidEvent, e.Type)
		}
		return e.Quota.Validate()
	case EventUsage:
		if e.Usage == nil {
			return fmt.Errorf("%w: %s without usage", ErrInvalidEvent, e.Type)
		}
	case EventSubagentSpawned:
		if e.Subagent == nil || e.Subagent.ThreadID == "" {
			return fmt.Errorf("%w: %s without thread id", ErrInvalidEvent, e.Type)
		}
	case EventBackgroundWork:
		if e.BackgroundCount == nil || *e.BackgroundCount < 0 {
			return fmt.Errorf("%w: %s without valid count", ErrInvalidEvent, e.Type)
		}
	case EventAutoReviewFinished, EventAutoReviewStarted:
		if e.Review == nil || e.Review.SourceID == "" || e.Review.Status == "" {
			return fmt.Errorf("%w: %s without an outcome", ErrInvalidEvent, e.Type)
		}
	case EventTodo:
		if err := ValidateTodos(e.Todos); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidEvent, err)
		}
	case EventJobs:
		for _, job := range e.Jobs {
			if err := job.Valid(); err != nil {
				return fmt.Errorf("%w: %w", ErrInvalidEvent, err)
			}
		}
	case EventTeamTask:
		if e.TeamTask == nil {
			return fmt.Errorf("%w: %s without team task", ErrInvalidEvent, e.Type)
		}
		if err := e.TeamTask.Validate(); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidEvent, err)
		}
	case EventTurnStarted, EventTurnEnded, EventSessionRemoved, EventGoal, EventMultiRunMembership, EventMessageQueueChanged:
	default:
		return fmt.Errorf("%w: unknown type %q", ErrInvalidEvent, e.Type)
	}
	return nil
}

// DetachItems replaces every event's Item with a copy. Mappers keep
// mutating their items after emitting them, while the events are stored
// and sent concurrently.
func DetachItems(events []Event) []Event {
	for i := range events {
		if it := events[i].Item; it != nil {
			c := *it
			c.textBuilder = nil
			c.Input = append([]byte(nil), it.Input...)
			c.Images = append([]string(nil), it.Images...)
			if it.ExitCode != nil {
				code := *it.ExitCode
				c.ExitCode = &code
			}
			events[i].Item = &c
		}
	}
	return events
}

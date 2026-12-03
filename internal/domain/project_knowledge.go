package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrInvalidProjectEntry = errors.New("invalid project knowledge entry")

type ProjectEntryKind string

const (
	ProjectNote ProjectEntryKind = "note"
	ProjectTodo ProjectEntryKind = "todo"
	ProjectPlan ProjectEntryKind = "plan"

	ProjectEntryMarkdownLimit = 64 << 10
)

type ProjectEntry struct {
	ID        string           `json:"id"`
	Kind      ProjectEntryKind `json:"kind"`
	Title     string           `json:"title"`
	Body      string           `json:"body"`
	Done      bool             `json:"done"`
	PlanID    string           `json:"planId,omitempty"`
	SessionID SessionID        `json:"sessionId,omitempty"`
	Source    *MessageSource   `json:"source,omitempty"`
	DependsOn []string         `json:"dependsOn,omitempty"`
	Blocked   bool             `json:"blocked,omitempty"`
	FromAgent bool             `json:"fromAgent,omitempty"`
	Revision  int64            `json:"revision"`
	UpdatedAt time.Time        `json:"updatedAt"`
}

type MessageSource struct {
	SessionID SessionID `json:"sessionId"`
	ItemID    ItemID    `json:"itemId"`
}

func (e ProjectEntry) Validate() error {
	switch {
	case e.Kind != ProjectNote && e.Kind != ProjectTodo && e.Kind != ProjectPlan:
		return fmt.Errorf("%w: choose a note, todo or plan", ErrInvalidProjectEntry)
	case strings.TrimSpace(e.Title) == "" || strings.ContainsAny(e.Title, "\r\n\x00") ||
		!utf8.ValidString(e.Title) || utf8.RuneCountInString(e.Title) > 120:
		return fmt.Errorf("%w: enter a title on one line, up to 120 characters", ErrInvalidProjectEntry)
	case !utf8.ValidString(e.Body) || strings.ContainsRune(e.Body, 0) || len(e.Body) > ProjectEntryMarkdownLimit:
		return fmt.Errorf("%w: Markdown must be UTF-8 and at most 64 KiB", ErrInvalidProjectEntry)
	case e.Done && e.Kind != ProjectTodo:
		return fmt.Errorf("%w: only a todo can be completed", ErrInvalidProjectEntry)
	case e.Source != nil && (e.Kind != ProjectNote || e.Source.SessionID == "" || e.Source.ItemID == ""):
		return fmt.Errorf("%w: a note source requires a session and message", ErrInvalidProjectEntry)
	case e.Kind == ProjectPlan && e.PlanID != "":
		return fmt.Errorf("%w: only notes and todos can belong to a plan", ErrInvalidProjectEntry)
	case len(e.DependsOn) > 0 && (e.Kind != ProjectTodo || e.PlanID == ""):
		return fmt.Errorf("%w: dependencies require a todo in a plan", ErrInvalidProjectEntry)
	case e.ID == "" && e.Revision != 0, e.ID != "" && e.Revision < 1:
		return fmt.Errorf("%w: revision is required for an update", ErrInvalidProjectEntry)
	}
	seen := make(map[string]bool, len(e.DependsOn))
	for _, id := range e.DependsOn {
		if id == "" || seen[id] {
			return fmt.Errorf("%w: choose distinct prerequisite tasks", ErrInvalidProjectEntry)
		}
		seen[id] = true
	}
	return nil
}

// ValidateDependencies checks a proposed edit against the adjacency list of
// the todos in its plan, before any edges are written.
func (e ProjectEntry) ValidateDependencies(graph map[string][]string) error {
	pending := append([]string(nil), e.DependsOn...)
	visited := map[string]bool{}
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if id == e.ID {
			return fmt.Errorf("%w: those dependencies would create a cycle", ErrInvalidProjectEntry)
		}
		if visited[id] {
			continue
		}
		dependencies, exists := graph[id]
		if !exists {
			return fmt.Errorf("%w: prerequisites must be tasks in the same plan", ErrInvalidProjectEntry)
		}
		visited[id] = true
		pending = append(pending, dependencies...)
	}
	return nil
}

// SetLinks applies optional edits. Moving to a different plan clears the old
// prerequisites unless the caller supplies replacements.
func (e *ProjectEntry) SetLinks(planID *string, dependsOn *[]string) {
	if planID != nil && *planID != e.PlanID {
		e.PlanID = *planID
		e.DependsOn = nil
	}
	if dependsOn != nil {
		e.DependsOn = *dependsOn
	}
}

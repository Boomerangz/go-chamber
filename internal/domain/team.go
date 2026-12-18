package domain

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type TeamTaskID string

func (id TeamTaskID) String() string { return string(id) }

func FormatTeamTaskID(n int) TeamTaskID {
	return TeamTaskID("task-" + strconv.Itoa(n))
}

func ParseTeamTaskID(id TeamTaskID) (int, error) {
	s := string(id)
	if !strings.HasPrefix(s, "task-") {
		return 0, fmt.Errorf("%w: invalid task id %q", ErrInvalidTeamTask, id)
	}
	n, err := strconv.Atoi(strings.TrimPrefix(s, "task-"))
	if err != nil || n <= 0 || FormatTeamTaskID(n) != id {
		return 0, fmt.Errorf("%w: invalid task id %q", ErrInvalidTeamTask, id)
	}
	return n, nil
}

type TeamTaskStatus string

const (
	TeamTaskPending    TeamTaskStatus = "pending"
	TeamTaskInProgress TeamTaskStatus = "in_progress"
	TeamTaskCompleted  TeamTaskStatus = "completed"
	TeamTaskDeleted    TeamTaskStatus = "deleted"
)

const (
	TeamTaskMaxSubjectRunes = 120
	TeamTaskMaxDescBytes    = 8 << 10
	TeamTaskMaxDependencies = 32
	TeamTaskMaxWriteScopes  = 32
	TeamTaskMaxScopeBytes   = 256
	TeamBoardMaxActiveTasks = 256
)

var (
	ErrInvalidTeamTask     = errors.New("invalid team task")
	ErrTeamDependencyCycle = errors.New("team task dependency cycle")
)

type TeamTask struct {
	ID          TeamTaskID     `json:"id"`
	Revision    int64          `json:"revision"`
	Subject     string         `json:"subject"`
	Description string         `json:"description,omitempty"`
	Status      TeamTaskStatus `json:"status"`
	OwnerID     SessionID      `json:"ownerId,omitempty"`
	OwnerName   string         `json:"ownerName,omitempty"`
	BlockedBy   []TeamTaskID   `json:"blockedBy,omitempty"`
	WriteScopes []string       `json:"writeScopes,omitempty"`
	UpdatedAt   time.Time      `json:"updatedAt"`
}

type TeamTaskView struct {
	TeamTask
	Blocked            bool     `json:"blocked"`
	Ready              bool     `json:"ready"`
	WriteScopeWarnings []string `json:"writeScopeWarnings,omitempty"`
}

type TeamBoard struct {
	RootID SessionID      `json:"rootId"`
	Tasks  []TeamTaskView `json:"tasks"`
}

func ValidTeamTaskStatus(status TeamTaskStatus) bool {
	switch status {
	case TeamTaskPending, TeamTaskInProgress, TeamTaskCompleted, TeamTaskDeleted:
		return true
	default:
		return false
	}
}

func (t TeamTask) Validate() error {
	if _, err := ParseTeamTaskID(t.ID); err != nil {
		return err
	}
	if t.Revision < 1 {
		return fmt.Errorf("%w: revision must be >= 1", ErrInvalidTeamTask)
	}
	if !ValidTeamTaskStatus(t.Status) {
		return fmt.Errorf("%w: unknown status %q", ErrInvalidTeamTask, t.Status)
	}
	subject := strings.TrimSpace(t.Subject)
	if subject == "" || strings.ContainsAny(t.Subject, "\r\n\x00") || utf8.RuneCountInString(subject) > TeamTaskMaxSubjectRunes {
		return fmt.Errorf("%w: subject must be a single non-empty line <= %d runes", ErrInvalidTeamTask, TeamTaskMaxSubjectRunes)
	}
	if len(t.Description) > TeamTaskMaxDescBytes || !utf8.ValidString(t.Description) {
		return fmt.Errorf("%w: description must be valid UTF-8 <= %d bytes", ErrInvalidTeamTask, TeamTaskMaxDescBytes)
	}
	if len(t.BlockedBy) > TeamTaskMaxDependencies {
		return fmt.Errorf("%w: blockedBy exceeds %d items", ErrInvalidTeamTask, TeamTaskMaxDependencies)
	}
	seenDeps := make(map[TeamTaskID]bool, len(t.BlockedBy))
	for _, dep := range t.BlockedBy {
		if _, err := ParseTeamTaskID(dep); err != nil {
			return err
		}
		if dep == t.ID || seenDeps[dep] {
			return fmt.Errorf("%w: invalid or duplicate dependency %q", ErrInvalidTeamTask, dep)
		}
		seenDeps[dep] = true
	}
	if _, err := NormalizeWriteScopes(t.WriteScopes); err != nil {
		return err
	}
	return nil
}

// NormalizeWriteScopes validates and normalizes relative advisory write scopes.
func NormalizeWriteScopes(scopes []string) ([]string, error) {
	if len(scopes) > TeamTaskMaxWriteScopes {
		return nil, fmt.Errorf("%w: writeScopes exceeds %d items", ErrInvalidTeamTask, TeamTaskMaxWriteScopes)
	}
	if len(scopes) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(scopes))
	seen := make(map[string]bool, len(scopes))
	for _, raw := range scopes {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || len(trimmed) > TeamTaskMaxScopeBytes || strings.ContainsAny(trimmed, "\r\n\x00") || strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "\\") {
			return nil, fmt.Errorf("%w: invalid writeScope %q", ErrInvalidTeamTask, raw)
		}
		cleaned := path.Clean(trimmed)
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
			return nil, fmt.Errorf("%w: writeScope %q must stay relative to workspace", ErrInvalidTeamTask, raw)
		}
		if seen[cleaned] {
			return nil, fmt.Errorf("%w: duplicate writeScope %q", ErrInvalidTeamTask, cleaned)
		}
		seen[cleaned] = true
		out = append(out, cleaned)
	}
	return out, nil
}

// WriteScopeOverlap reports whether two cleaned relative paths refer to the same
// path or one is an ancestor directory of the other.
func WriteScopeOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// ValidateTeamDependencies ensures every dependency exists, is not deleted, and
// introduces no cycle when id depends on deps.
func ValidateTeamDependencies(existing map[TeamTaskID]TeamTask, id TeamTaskID, deps []TeamTaskID) error {
	for _, dep := range deps {
		if dep == id {
			return fmt.Errorf("%w: %s cannot depend on itself", ErrTeamDependencyCycle, id)
		}
		target, ok := existing[dep]
		if !ok || target.Status == TeamTaskDeleted {
			return fmt.Errorf("%w: dependency %s does not exist", ErrInvalidTeamTask, dep)
		}
	}
	// Check if id is reachable from any dep in the dependency graph.
	visited := make(map[TeamTaskID]bool, len(existing))
	var dfs func(cur TeamTaskID) bool
	dfs = func(cur TeamTaskID) bool {
		if cur == id {
			return true
		}
		if visited[cur] {
			return false
		}
		visited[cur] = true
		t, ok := existing[cur]
		if !ok || t.Status == TeamTaskDeleted {
			return false
		}
		for _, next := range t.BlockedBy {
			if dfs(next) {
				return true
			}
		}
		return false
	}
	for _, dep := range deps {
		if dfs(dep) {
			return fmt.Errorf("%w: adding dependency %s -> %s creates a cycle", ErrTeamDependencyCycle, id, dep)
		}
	}
	return nil
}

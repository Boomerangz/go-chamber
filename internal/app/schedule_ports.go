package app

import (
	"errors"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrInvalidScheduledTask     = errors.New("invalid scheduled task")
	ErrScheduledTaskMissing     = errors.New("scheduled task not found")
	ErrScheduledTaskChanged     = errors.New("scheduled task changed; reload and try again")
	ErrScheduledWorktreeChanged = errors.New("the worktree no longer belongs to this run")
)

type ScheduledTaskInput struct {
	Name            string              `json:"name"`
	Prompt          string              `json:"prompt"`
	Cwd             string              `json:"cwd"` // An empty directory starts a standalone chat.
	Agent           domain.AgentKind    `json:"agent"`
	Model           string              `json:"model"`
	Effort          string              `json:"effort"`
	Enabled         bool                `json:"enabled"`
	Goal            bool                `json:"goal"`
	TokenBudget     int64               `json:"tokenBudget"`
	TargetSessionID domain.SessionID    `json:"targetSessionId,omitempty"`
	RunInWorktree   bool                `json:"runInWorktree,omitempty"`
	BaseBranch      string              `json:"baseBranch,omitempty"`
	CleanupWorktree bool                `json:"cleanupWorktree,omitempty"`
	Schedule        domain.TaskSchedule `json:"schedule"`
}

type ScheduledLoop struct {
	Path        string `json:"path"`
	Project     bool   `json:"project"`
	FileEnabled bool   `json:"fileEnabled"`
	Version     string `json:"version"`
	Issue       string `json:"issue,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Approved    string `json:"approved,omitempty"`
	Shadowed    bool   `json:"shadowed,omitempty"`
}

type ScheduledTask struct {
	ScheduledTaskInput
	ID              string         `json:"id"`
	Revision        int64          `json:"revision"`
	NextAt          time.Time      `json:"nextAt,omitzero"`
	PermissionMode  string         `json:"permissionMode,omitempty"`
	Loop            *ScheduledLoop `json:"loop,omitempty"`
	ScheduleVersion int            `json:"-"`
}

type ScheduledRun struct {
	ID              string           `json:"id"`
	TaskID          string           `json:"taskId"`
	SessionID       domain.SessionID `json:"sessionId,omitempty"`
	ScheduledFor    time.Time        `json:"scheduledFor,omitzero"`
	StartedAt       time.Time        `json:"startedAt"`
	Status          string           `json:"status"`
	Error           string           `json:"error,omitempty"`
	ExistingSession bool             `json:"existingSession,omitempty"`
	CleanupStatus   string           `json:"cleanupStatus,omitempty"`
	CleanupError    string           `json:"cleanupError,omitempty"`
}

type ScheduledWorktreeCleanup struct {
	RunID     string
	SessionID domain.SessionID
	Worktree  domain.Worktree
	Status    string
	Error     string
	RunStatus string
}

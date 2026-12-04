package app

import (
	"context"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func (m *Manager) LaunchScheduledTask(ctx context.Context, task ScheduledTask, worktrees *Worktrees) (domain.SessionID, error) {
	input := ChatInput{Agent: task.Agent, Model: task.Model, Effort: task.Effort, PermissionMode: task.PermissionMode}
	if input.Agent == "" {
		input.Agent = domain.AgentNative
		if task.Cwd == "" && m.cfg.ChatDefaults != nil {
			// Only saved choices override the scheduler's Native fallback.
			defaults, err := m.cfg.ChatDefaults.LoadChatDefaults(ctx)
			if err != nil {
				return "", err
			}
			if defaults.Agent != "" {
				input.Agent = defaults.Agent
			}
			if input.Model == "" && input.Effort == "" {
				input.Model, input.Effort = defaults.Model, defaults.Effort
			}
		}
	}
	if task.Goal && input.Agent != domain.AgentNative {
		return "", fmt.Errorf("%w: scheduled goals require Native", ErrInvalidScheduledTask)
	}
	var session domain.SessionSnapshot
	var err error
	switch {
	case task.RunInWorktree:
		if worktrees == nil {
			return "", fmt.Errorf("%w: worktree creation is unavailable", ErrInvalidScheduledTask)
		}
		name := "scheduled-" + randomID()[:12]
		session, err = worktrees.CreateFromBranch(ctx, input.Agent, task.Cwd, name, task.BaseBranch)
		if err == nil && task.CleanupWorktree {
			track, ok := ctx.Value(scheduledWorktreeTrackerKey{}).(scheduledWorktreeTracker)
			if !ok {
				return session.ID, fmt.Errorf("%w: automatic worktree cleanup is unavailable", ErrInvalidScheduledTask)
			}
			err = track(ctx, session)
		}
	case task.Cwd == "":
		session, err = m.CreateChat(ctx, input)
	default:
		session, err = m.CreateSession(ctx, input.Agent, task.Cwd)
	}
	if err == nil && task.Cwd != "" && (input.Model != "" || input.Effort != "") {
		_, err = m.SetModel(ctx, session.ID, input.Model, input.Effort)
	}
	if err == nil && task.Cwd != "" && input.PermissionMode != "" {
		_, err = m.SetPermissionMode(ctx, session.ID, input.PermissionMode)
	}
	if err != nil {
		return session.ID, err
	}
	if _, err := m.RenameSession(ctx, session.ID, task.Name); err != nil {
		return session.ID, err
	}
	ctx = WithOrigin(ctx, domain.OriginScheduled)
	if task.Goal {
		return session.ID, m.ChangeNativeGoal(ctx, session.ID, GoalCommand{Kind: "set", Objective: task.Prompt, Budget: task.TokenBudget}, nil)
	}
	return session.ID, m.SendMessage(ctx, session.ID, task.Prompt)
}

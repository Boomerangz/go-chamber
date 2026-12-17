package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrInvalidNativeGoal = errors.New("invalid Native goal")

type NativeGoalReader interface {
	LoadGoal(context.Context, string) (*domain.Goal, error)
	LoadTodos(context.Context, string) ([]domain.TodoItem, error)
}

type nativeGoalSender interface {
	SendGoal(context.Context, domain.TurnID, GoalCommand, []Image) error
}

func (m *Manager) restoreNativeGoal(ctx context.Context, session *domain.Session) error {
	if m.cfg.NativeGoals == nil || session.Agent() != domain.AgentNative || session.NativeID() == "" {
		return nil
	}
	goal, err := m.cfg.NativeGoals.LoadGoal(ctx, session.NativeID())
	if err != nil {
		return err
	}
	if goal != nil {
		goal.Pause("interrupted by a restart")
		session.SetGoal(goal)
	}
	todos, err := m.cfg.NativeGoals.LoadTodos(ctx, session.NativeID())
	if err != nil {
		return err
	}
	if len(todos) > 0 {
		session.SetTodos(todos)
	}
	return nil
}

// ChangeNativeGoal uses the same runtime and turn lifecycle as /goal.
func (m *Manager) ChangeNativeGoal(ctx context.Context, id domain.SessionID, command GoalCommand, images []Image) error {
	return m.changeNativeGoal(ctx, id, command, images, inputOptions{})
}

func (m *Manager) changeNativeGoal(ctx context.Context, id domain.SessionID, command GoalCommand, images []Image, options inputOptions) error {
	session, err := m.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if session.Agent != domain.AgentNative || session.ParentID != "" {
		return fmt.Errorf("%w: a root Native session is required", ErrInvalidNativeGoal)
	}
	goal := session.Goal
	if command.Kind == "pause" && goal.Active() {
		return m.Interrupt(ctx, id)
	}
	switch command.Kind {
	case "set":
		if goal != nil {
			return fmt.Errorf("%w: remove the existing goal to start a new one", ErrInvalidNativeGoal)
		}
	case "edit", "resume", "clear":
		if goal == nil || (command.Kind != "clear" && goal.Status == domain.GoalComplete) {
			return fmt.Errorf("%w: no editable goal", ErrInvalidNativeGoal)
		}
		if goal.Active() {
			return domain.ErrSessionBusy
		}
		if command.Kind == "resume" && goal.TokenBudget > 0 && goal.TokensUsed >= goal.TokenBudget {
			return fmt.Errorf("%w: raise the token budget before resuming", ErrInvalidNativeGoal)
		}
	default:
		return fmt.Errorf("%w: unknown or unavailable action", ErrInvalidNativeGoal)
	}
	if command.Kind == "set" || command.Kind == "edit" {
		if command.Kind == "set" && !command.savedPlan && (localTextMarker.MatchString(command.Objective) || officeAttachmentMarker.MatchString(command.Objective)) {
			command.draft = command.Objective
			command.Objective = nativeLocalFileNames(command.Objective)
		}
		validate := command.newGoal
		if command.Kind == "edit" {
			validate = goal.WithObjective
		}
		checked, err := validate(command.Objective)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidNativeGoal, err)
		}
		if command.Budget < 0 {
			return fmt.Errorf("%w: a token budget must be zero or positive", ErrInvalidNativeGoal)
		}
		command.Objective = checked.Objective
	}
	if command.Kind != "set" && len(images) > 0 {
		return fmt.Errorf("%w: attach images when starting a goal", ErrInvalidNativeGoal)
	}
	text := command.Objective
	if command.draft != "" {
		text = command.draft
	}
	text += command.extraOffice
	options.goal = &command
	return m.sendInput(ctx, id, text, images, options)
}

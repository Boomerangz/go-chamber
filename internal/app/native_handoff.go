package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrInvalidNativeHandoff = errors.New("invalid Native handoff")

type HandoffSourceReader interface {
	HandoffItem(context.Context, domain.SessionID, domain.ItemID) (*domain.Item, error)
}

type NativeHandoffInput struct {
	Assignment *string `json:"assignment,omitempty"`
	Goal       bool    `json:"goal"`
	Budget     int64   `json:"tokenBudget,omitempty"`
	Worktree   bool    `json:"worktree"`
	Branch     string  `json:"branch,omitempty"`
}

type NativeHandoffResult struct {
	Session    domain.SessionSnapshot `json:"session"`
	StartError string                 `json:"startError,omitempty"`
	Draft      string                 `json:"draft,omitempty"`
}

type NativeHandoffs struct {
	sessions   *Manager
	worktrees  *Worktrees
	git        MultiRunGit
	sources    HandoffSourceReader
	officeDir  string
	copyOffice func(context.Context, domain.SessionID, domain.SessionID, []string) ([]string, error)
}

func NewNativeHandoffs(sessions *Manager, worktrees *Worktrees, git MultiRunGit, sources HandoffSourceReader) *NativeHandoffs {
	return &NativeHandoffs{sessions: sessions, worktrees: worktrees, git: git, sources: sources}
}

func (h *NativeHandoffs) WithOfficeAttachments(dir string, copyFiles func(context.Context, domain.SessionID, domain.SessionID, []string) ([]string, error)) *NativeHandoffs {
	h.officeDir, h.copyOffice = dir, copyFiles
	return h
}

func (h *NativeHandoffs) Start(ctx context.Context, id domain.SessionID, itemID domain.ItemID, in NativeHandoffInput) (NativeHandoffResult, error) {
	source, err := h.sessions.GetSession(ctx, id)
	if err != nil {
		return NativeHandoffResult{}, err
	}
	if source.Agent != domain.AgentNative {
		return NativeHandoffResult{}, fmt.Errorf("%w: choose an answer or plan from a Native session", ErrInvalidNativeHandoff)
	}
	item, err := h.sources.HandoffItem(ctx, id, itemID)
	if err != nil {
		return NativeHandoffResult{}, err
	}
	if item == nil || item.Status != domain.ItemCompleted || item.ParentItemID != "" ||
		(item.Kind != domain.ItemAssistantMessage && item.Kind != domain.ItemPlan) || strings.TrimSpace(item.Text) == "" {
		return NativeHandoffResult{}, fmt.Errorf("%w: choose a finished answer or plan from the session", ErrInvalidNativeHandoff)
	}
	assignment := strings.TrimSpace(item.Text)
	if in.Assignment != nil {
		assignment = strings.TrimSpace(*in.Assignment)
	}
	if assignment == "" || in.Budget < 0 {
		return NativeHandoffResult{}, fmt.Errorf("%w: an assignment and a nonnegative budget are required", ErrInvalidNativeHandoff)
	}
	if in.Goal {
		if _, err := domain.NewGoal(assignment); err != nil {
			return NativeHandoffResult{}, fmt.Errorf("%w: %w", ErrInvalidNativeHandoff, err)
		}
	}

	session, err := h.create(ctx, source, in)
	if err != nil {
		return NativeHandoffResult{}, err
	}
	result := NativeHandoffResult{Session: session}
	assignment, office, err := h.transferOffice(ctx, id, session.ID, item, assignment)
	prompt := "Assignment from another session:\n\n" + assignment
	if in.Goal {
		prompt = assignment
	}
	prompt += office
	if err != nil {
		return result.withDraft(prompt, err), nil
	}
	if source.Model != "" || source.Effort != "" {
		if updated, setupErr := h.sessions.SetModel(ctx, session.ID, source.Model, source.Effort); setupErr == nil {
			result.Session = updated
		} else {
			return result.withDraft(prompt, setupErr), nil
		}
	}
	if in.Goal {
		err = h.sessions.ChangeNativeGoal(ctx, session.ID, GoalCommand{Kind: "set", Objective: assignment, Budget: in.Budget, extraOffice: office}, nil)
	} else {
		err = h.sessions.SendMessage(ctx, session.ID, prompt)
	}
	if err != nil {
		return result.withDraft(prompt, err), nil
	}
	return result, nil
}

func (result NativeHandoffResult) withDraft(prompt string, err error) NativeHandoffResult {
	result.Draft, result.StartError = prompt, err.Error()
	return result
}

func (h *NativeHandoffs) create(ctx context.Context, source domain.SessionSnapshot, in NativeHandoffInput) (domain.SessionSnapshot, error) {
	if source.ChatWorkspace != "" {
		if in.Worktree {
			return domain.SessionSnapshot{}, fmt.Errorf("%w: a chat cannot use a worktree", ErrInvalidNativeHandoff)
		}
		return h.sessions.CreateChat(ctx, ChatInput{Agent: domain.AgentNative, Model: source.Model, Effort: source.Effort})
	}
	cwd, repo := source.Cwd, source.Cwd
	if source.Worktree != nil {
		repo = source.Worktree.Repo
		if source.Worktree.Removed {
			cwd = repo
		}
	}
	if !in.Worktree {
		return h.sessions.CreateSession(ctx, domain.AgentNative, cwd)
	}
	if h.git == nil || h.worktrees == nil {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: worktree creation is unavailable", ErrInvalidNativeHandoff)
	}
	base, err := h.git.ResolveWorktreeBase(ctx, cwd, "")
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	name := strings.TrimSpace(in.Branch)
	if name == "" {
		name = "handoff-" + randomID()[:8]
	}
	return h.worktrees.start(ctx, domain.AgentNative, repo, name, func(ctx context.Context, root, path, branch string) (domain.Worktree, error) {
		return h.git.AddWorktreeAt(context.WithoutCancel(ctx), root, path, branch, base)
	}, true)
}

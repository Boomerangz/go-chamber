package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	ErrInvalidNativeDelegation     = errors.New("invalid Native delegation")
	ErrNativeDelegationUnavailable = errors.New("native delegation is unavailable")
)

type NativeDelegationInput struct {
	Task           string `json:"task"`
	Model          string `json:"model"`
	PermissionMode string `json:"permissionMode"`
	Worktree       bool   `json:"worktree"`
}

type nativeDelegationRuntime interface {
	DelegateNative(context.Context, NativeDelegationInput, string) (domain.SessionSnapshot, error)
}

// DelegateNative starts a background child from a task entered by the user.
func (m *Manager) DelegateNative(ctx context.Context, id domain.SessionID, input NativeDelegationInput) (domain.SessionSnapshot, error) {
	parent, err := m.session(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	m.mu.Lock()
	snap := parent.Snapshot()
	m.mu.Unlock()
	if snap.Agent != domain.AgentNative || snap.ParentID != "" || !snap.ArchivedAt.IsZero() {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: active root Native session required", ErrInvalidNativeDelegation)
	}
	input.Task = strings.TrimSpace(input.Task)
	if input.Task == "" || len(input.Task) > 128<<10 {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: task is empty or exceeds 128 KiB", ErrInvalidNativeDelegation)
	}
	if input.PermissionMode == "" && snap.PermissionMode == "" {
		input.PermissionMode = "auto"
	}
	input.PermissionMode, err = domain.NativeChildPermissionMode(snap.PermissionMode, input.PermissionMode)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if input.Model == "" {
		input.Model = snap.Model
	}
	runtime, err := m.ensureRuntime(ctx, parent)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	delegator, ok := runtime.(nativeDelegationRuntime)
	if !ok {
		return domain.SessionSnapshot{}, ErrNativeDelegationUnavailable
	}
	// A fresh parent has no persisted journal reference until its first attach.
	if _, err = m.announce(ctx, parent); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return delegator.DelegateNative(ctx, input, titleFromText(input.Task))
}

type NativeChildRequest struct {
	ThreadID       string
	Title          string
	Model          string
	Effort         string
	PermissionMode string
	Worktree       bool
	// WorktreeApprovedInMode is the permission mode used to authorize a
	// model-initiated checkout. An empty value denotes an owner's direct request.
	WorktreeApprovedInMode string
}

// StartNativeChild attaches a child before reporting success to its parent.
// A new branch belongs to the child session and uses the ordinary worktree lifecycle.
func (m *Manager) StartNativeChild(ctx context.Context, parentID domain.SessionID, req NativeChildRequest, worktrees *Worktrees) (_ domain.SessionSnapshot, err error) {
	if err := ctx.Err(); err != nil {
		return domain.SessionSnapshot{}, err
	}
	parent, err := m.session(ctx, parentID)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if parent.Agent() != domain.AgentNative || parent.ParentID() != "" || req.ThreadID == "" {
		return domain.SessionSnapshot{}, errors.New("native delegation requires a root Native session and a child thread")
	}
	m.mu.Lock()
	parentMode := parent.PermissionMode()
	m.mu.Unlock()
	req.PermissionMode, err = domain.NativeChildPermissionMode(parentMode, req.PermissionMode)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	cwd := parent.Cwd()
	var wt *domain.Worktree
	if req.Worktree {
		if parent.ChatWorkspace() != "" {
			return domain.SessionSnapshot{}, fmt.Errorf("%w: a chat cannot use a worktree", domain.ErrInvalidSession)
		}
		if _, err := domain.NativeChildPermissionMode(parentMode, req.WorktreeApprovedInMode); err != nil {
			return domain.SessionSnapshot{}, fmt.Errorf("parent permissions changed after worktree authorization: %w", err)
		}
		if worktrees == nil {
			return domain.SessionSnapshot{}, errors.New("native worktrees are unavailable")
		}
		// Finish creating the checkout before checking cancellation so Git
		// cannot be interrupted between creating the branch and the worktree.
		created, createErr := worktrees.add(context.WithoutCancel(ctx), cwd, "native-"+req.ThreadID, worktrees.cfg.Git.AddWorktree)
		if createErr != nil {
			return domain.SessionSnapshot{}, fmt.Errorf("create child worktree: %w", createErr)
		}
		wt, cwd = &created, created.Path
		defer func() {
			if err != nil && wt != nil {
				err = errors.Join(err, worktrees.discard(context.WithoutCancel(ctx), *wt, true))
			}
		}()
	}
	if err := ctx.Err(); err != nil {
		return domain.SessionSnapshot{}, err
	}
	id := domain.SessionID(m.cfg.NewID())
	child, err := domain.NewChildSession(id, domain.AgentNative, cwd, parentID)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if req.Title != "" {
		child.Rename(req.Title)
	}
	child.Touch(m.cfg.Now().UTC())
	for _, setupErr := range []error{
		child.SetModel(req.Model, req.Effort),
		child.SetPermissionMode(req.PermissionMode),
		child.SetPreset(parent.Preset()),
		child.SetChatWorkspace(parent.ChatWorkspace()),
		child.SetWorktree(wt),
	} {
		if setupErr != nil {
			return domain.SessionSnapshot{}, setupErr
		}
	}
	if err := m.saveNativeChild(ctx, parent, child); err != nil {
		return domain.SessionSnapshot{}, err
	}
	if _, err := m.ensureRuntimeFor(ctx, child, req.ThreadID, true, false, nil); err != nil {
		if cleanupErr := m.DeleteSession(context.WithoutCancel(ctx), id); cleanupErr != nil {
			wt = nil // The surviving session still owns the worktree.
			return domain.SessionSnapshot{}, errors.Join(err, cleanupErr)
		}
		return domain.SessionSnapshot{}, err
	}
	m.cfg.Bus.Publish(domain.Event{SessionID: parentID, Type: domain.EventSubagentSpawned, Subagent: &domain.SubagentSpawn{ThreadID: req.ThreadID, Title: req.Title}})
	m.settle(child)
	m.mu.Lock()
	defer m.mu.Unlock()
	return child.Snapshot(), nil
}

func (m *Manager) saveNativeChild(ctx context.Context, parent, child *domain.Session) error {
	m.chatMu.Lock()
	defer m.chatMu.Unlock()
	m.mu.Lock()
	live := m.sessions[parent.ID()] == parent
	m.mu.Unlock()
	if !live {
		return ErrSessionNotFound
	}
	if err := m.cfg.Repo.Save(ctx, child.Snapshot()); err != nil {
		return err
	}
	m.mu.Lock()
	m.sessions[child.ID()] = child
	m.mu.Unlock()
	return nil
}

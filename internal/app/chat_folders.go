package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var ErrChatsUnavailable = errors.New("standalone chats are unavailable")

type ChatFolders interface {
	CreateChatFolder(ctx context.Context, id domain.SessionID) (string, error)
	ChatFolderKey(cwd string) domain.SessionID
	RemoveChatFolder(ctx context.Context, id domain.SessionID) error
}

type ChatInput struct {
	Agent          domain.AgentKind `json:"agent"`
	Model          string           `json:"model"`
	Effort         string           `json:"effort"`
	StepLimit      int              `json:"stepLimit,omitempty"`
	PermissionMode string           `json:"permissionMode"`
}

func (m *Manager) CreateChat(ctx context.Context, in ChatInput) (_ domain.SessionSnapshot, err error) {
	if m.cfg.ChatFolders == nil {
		return domain.SessionSnapshot{}, ErrChatsUnavailable
	}
	if in.Agent == "" {
		defaults, err := m.GetChatDefaults(ctx)
		if err != nil {
			return domain.SessionSnapshot{}, err
		}
		in.Agent = defaults.Agent
		if in.Model == "" && in.Effort == "" {
			in.Model, in.Effort = defaults.Model, defaults.Effort
		}
		if in.StepLimit == 0 {
			in.StepLimit = defaults.StepLimit
		}
	}
	if !in.Agent.Valid() {
		return domain.SessionSnapshot{}, fmt.Errorf("%w: invalid chat agent", domain.ErrInvalidSession)
	}
	if in.Agent == domain.AgentNative && m.modelSettings != nil {
		if resolved, rerr := m.modelSettings.ResolveForNewSession(ctx, "", true, ResolvedNativeChoice{
			Model:     in.Model,
			Effort:    in.Effort,
			StepLimit: in.StepLimit,
		}, ""); rerr == nil {
			in.Model = resolved.Model
			in.Effort = resolved.Effort
			in.StepLimit = resolved.StepLimit
		}
	}
	id := domain.SessionID(m.cfg.NewID())
	m.chatMu.Lock()
	defer m.chatMu.Unlock()
	cwd, err := m.cfg.ChatFolders.CreateChatFolder(ctx, id)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, m.cfg.ChatFolders.RemoveChatFolder(context.WithoutCancel(ctx), id))
		}
	}()
	session, err := domain.NewSession(id, in.Agent, cwd)
	if err != nil {
		return domain.SessionSnapshot{}, err
	}
	if err := errors.Join(session.SetChatWorkspace(id), session.SetModel(in.Model, in.Effort), session.SetStepLimit(in.StepLimit), session.SetPermissionMode(in.PermissionMode)); err != nil {
		return domain.SessionSnapshot{}, err
	}
	return m.registerSessionLocked(ctx, session)
}

func (m *Manager) joinChatFolder(ctx context.Context, session *domain.Session) error {
	key := m.cfg.ChatFolders.ChatFolderKey(session.Cwd())
	if key == "" {
		return nil
	}
	sessions, err := m.cfg.Repo.List(ctx)
	if err != nil {
		return err
	}
	for _, snapshot := range sessions {
		if snapshot.ChatWorkspace == key {
			return session.SetChatWorkspace(key)
		}
	}
	return fmt.Errorf("%w: the chat folder has no owning session", domain.ErrInvalidSession)
}

// Only saved sessions can own a folder. Archived sessions count as owners.
// The caller holds chatMu so another registration can't race this check.
func (m *Manager) removeUnusedChatFolders(ctx context.Context, removed []*domain.Session) error {
	if m.cfg.ChatFolders == nil {
		return nil
	}
	keys := make(map[domain.SessionID]bool)
	for _, session := range removed {
		if key := session.ChatWorkspace(); key != "" {
			keys[key] = true
		}
	}
	if len(keys) == 0 {
		return nil
	}
	remaining, err := m.cfg.Repo.List(ctx)
	if err != nil {
		return err
	}
	for _, session := range remaining {
		delete(keys, session.ChatWorkspace)
	}
	for key := range keys {
		err = errors.Join(err, m.cfg.ChatFolders.RemoveChatFolder(ctx, key))
	}
	return err
}

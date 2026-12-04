package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type testChatFolders map[domain.SessionID]string

type testChatDefaults struct{ value ChatDefaults }

func (d *testChatDefaults) LoadChatDefaults(context.Context) (ChatDefaults, error) {
	return d.value, nil
}

func (d *testChatDefaults) SaveChatDefaults(_ context.Context, value ChatDefaults) error {
	d.value = value
	return nil
}

func TestChatDefaultsUsesAnAvailableAgentWhenUnset(t *testing.T) {
	m, _, _, _ := newArchiveManager(t)
	m.cfg.ChatDefaults = &testChatDefaults{}
	got, err := m.GetChatDefaults(t.Context())
	if err != nil || got.Agent != domain.AgentClaude {
		t.Fatalf("defaults = %+v, %v", got, err)
	}
}

func TestCreateChatUsesSavedDefaultsForImplicitRequests(t *testing.T) {
	ctx := t.Context()
	m, _, _, _ := newArchiveManager(t)
	m.cfg.ChatFolders = testChatFolders{}
	m.cfg.ChatDefaults = &testChatDefaults{}
	configured := ChatDefaults{Agent: domain.AgentCodex, Model: "chat-model", Effort: "high"}
	if _, err := m.SetChatDefaults(ctx, configured); err != nil {
		t.Fatal(err)
	}
	implicit, err := m.CreateChat(ctx, ChatInput{})
	if err != nil || implicit.Agent != configured.Agent || implicit.Model != configured.Model || implicit.Effort != configured.Effort {
		t.Fatalf("implicit chat %+v, %v", implicit, err)
	}
	other, err := m.CreateChat(ctx, ChatInput{Agent: domain.AgentNative, Model: "local", Effort: "low"})
	if err != nil || other.Agent != domain.AgentNative || other.Model != "local" || other.Effort != "low" {
		t.Fatalf("override chat %+v, %v", other, err)
	}
	if _, err := m.SetChatDefaults(ctx, ChatDefaults{Agent: domain.AgentCodex, Effort: "high"}); !errors.Is(err, domain.ErrInvalidModel) {
		t.Fatalf("reasoning without a model was accepted: %v", err)
	}
	if got, err := m.GetChatDefaults(ctx); err != nil || got != configured {
		t.Fatalf("failed save changed profile: %+v, %v", got, err)
	}
}

func (f testChatFolders) CreateChatFolder(_ context.Context, id domain.SessionID) (string, error) {
	cwd := filepath.Join("/chats", string(id))
	f[id] = cwd
	return cwd, nil
}

func (f testChatFolders) ChatFolderKey(cwd string) domain.SessionID {
	for key, dir := range f {
		if cwd == dir {
			return key
		}
	}
	return ""
}

func (f testChatFolders) RemoveChatFolder(_ context.Context, id domain.SessionID) error {
	delete(f, id)
	return nil
}

func TestChatFoldersFollowPersistedSessionsIncludingArchivedOwners(t *testing.T) {
	ctx := t.Context()
	m, _, _, _ := newArchiveManager(t)
	if _, err := m.CreateChat(ctx, ChatInput{}); !errors.Is(err, ErrChatsUnavailable) {
		t.Fatalf("no store = %v", err)
	}
	folders := testChatFolders{}
	m.cfg.ChatFolders = folders
	if _, err := m.CreateChat(ctx, ChatInput{PermissionMode: "invalid"}); !errors.Is(err, domain.ErrInvalidPermissionMode) || len(folders) != 0 {
		t.Fatalf("invalid setup left %v, err = %v", folders, err)
	}
	chat, err := m.CreateChat(ctx, ChatInput{Model: "test:fresh"})
	if err != nil || chat.Agent != domain.AgentNative || chat.ChatWorkspace != chat.ID || chat.Model != "test:fresh" {
		t.Fatalf("chat = %+v, %v", chat, err)
	}
	second, err := m.CreateSession(ctx, domain.AgentNative, chat.Cwd)
	if err != nil || second.ChatWorkspace != chat.ID {
		t.Fatalf("session in chat directory = %+v, %v", second, err)
	}
	if _, err := m.ArchiveSession(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteSession(ctx, chat.ID); err != nil || folders[chat.ID] != chat.Cwd {
		t.Fatalf("deleting first owner left %v, err = %v", folders, err)
	}
	if err := m.DeleteSession(ctx, second.ID); err != nil || len(folders) != 0 {
		t.Fatalf("deleting final owner left %v, err = %v", folders, err)
	}
}

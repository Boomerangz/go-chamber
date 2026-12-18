package nativecore

import (
	"context"
	"reflect"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type memoryMCP map[string]map[string]NativeMCPEntry

func (m memoryMCP) ListNativeMCP(_ context.Context, project string) ([]NativeMCPEntry, error) {
	var entries []NativeMCPEntry
	for _, entry := range m[project] {
		entries = append(entries, entry)
	}
	return entries, nil
}

func (m memoryMCP) SaveNativeMCP(_ context.Context, project string, entry NativeMCPEntry) error {
	if m[project] == nil {
		m[project] = make(map[string]NativeMCPEntry)
	}
	m[project][entry.Name] = entry
	return nil
}

func (m memoryMCP) DeleteNativeMCP(_ context.Context, project, name string) error {
	delete(m[project], name)
	return nil
}

func TestNativeMCPSettingsShareProjectAcrossWorktreeAndKeepDisabledOverride(t *testing.T) {
	ctx := context.Background()
	m, sessions, _, _ := newArchiveManager(t)
	git := &fakeGit{}
	main, _ := m.CreateSession(ctx, domain.AgentNative, "/repo")
	other, _ := m.CreateSession(ctx, domain.AgentNative, "/other")
	worktree := domain.Worktree{Repo: "/repo", Path: "/worktrees/new", Branch: "chamber/new", Base: "commit"}
	wt, _ := m.CreateSession(ctx, domain.AgentNative, worktree.Path)
	if _, err := m.SetWorktree(ctx, wt.ID, &worktree); err != nil {
		t.Fatal(err)
	}
	settings := NewNativeMCPSettings(memoryMCP{}, sessions, git.Toplevel, []domain.MCPConnection{{Name: "legacy", Command: "test"}})
	global := NativeMCPEntry{MCPConnection: domain.MCPConnection{Name: "global", Command: "test"}, Enabled: true}
	project := NativeMCPEntry{MCPConnection: domain.MCPConnection{Name: "project", URL: "https://example.test/mcp"}, Enabled: true}
	disabled := NativeMCPEntry{MCPConnection: domain.MCPConnection{Name: "legacy", Command: "test"}}
	for _, entry := range []struct {
		scope string
		value NativeMCPEntry
	}{{"personal", global}, {"project", project}, {"project", disabled}} {
		if err := settings.Save(ctx, main.ID, entry.scope, entry.value); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[domain.SessionID][]domain.MCPConnection{
		main.ID:  {global.MCPConnection, project.MCPConnection},
		wt.ID:    {global.MCPConnection, project.MCPConnection},
		other.ID: {global.MCPConnection, {Name: "legacy", Command: "test"}},
	} {
		got, err := settings.Effective(ctx, id)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %+v, want %+v, err %v", id, got, want, err)
		}
	}
	if err := settings.Save(ctx, "", "project", project); err == nil {
		t.Fatal("project setting was saved without a session")
	}
}

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type delegationTools struct {
	nativeTestTools
	delegate func(NativeDelegationInput, string) (domain.SessionSnapshot, error)
}

func (d *delegationTools) DelegateNative(_ context.Context, input NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
	return d.delegate(input, title)
}

func TestNativeDelegationAttachesAndSavesTheParentFirst(t *testing.T) {
	ctx := context.Background()
	m, repo, _, factory := newArchiveManager(t)
	parent, err := m.CreateSession(ctx, domain.AgentNative, "/project")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetModel(ctx, parent.ID, "openrouter:reviewer", "high"); err != nil {
		t.Fatal(err)
	}
	child := domain.SessionSnapshot{ID: "child", Agent: domain.AgentNative, ParentID: parent.ID}
	tools := &delegationTools{delegate: func(input NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
		saved, err := repo.Get(ctx, parent.ID)
		if err != nil || saved.NativeID != "journal" {
			t.Fatalf("parent journal was not saved: %+v, %v", saved, err)
		}
		want := NativeDelegationInput{Task: "Review the patch", Model: "openrouter:reviewer", PermissionMode: "auto", Worktree: true}
		if input != want || title != "Review the patch" {
			t.Fatalf("delegated %+v titled %q", input, title)
		}
		return child, nil
	}}
	factory.next = NewNativeRuntime(NativeRuntimeConfig{
		SessionID: parent.ID, Conversation: domain.Conversation{ID: "journal", Model: "openrouter:reviewer", Effort: "high"}, Tools: tools,
	})
	got, err := m.DelegateNative(ctx, parent.ID, NativeDelegationInput{Task: " Review the patch ", Worktree: true})
	if err != nil || got.ID != child.ID || got.ParentID != parent.ID {
		t.Fatalf("child = %+v, err = %v", got, err)
	}
}

func TestNativeDelegationRejectsInvalidRequestsBeforeAttach(t *testing.T) {
	ctx := context.Background()
	m, repo, _, factory := newArchiveManager(t)
	for _, session := range []domain.SessionSnapshot{
		{ID: "root", Agent: domain.AgentNative, PermissionMode: "read-only"},
		{ID: "child", Agent: domain.AgentNative, ParentID: "root"},
		{ID: "archived", Agent: domain.AgentNative, ArchivedAt: archiveClock},
		{ID: "claude", Agent: domain.AgentClaude},
	} {
		session.Cwd = "/project"
		session.Status = domain.StatusDetached
		if err := repo.Save(ctx, session); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		id    domain.SessionID
		input NativeDelegationInput
		err   error
	}{
		{"child", NativeDelegationInput{Task: "review"}, ErrInvalidNativeDelegation},
		{"archived", NativeDelegationInput{Task: "review"}, ErrInvalidNativeDelegation},
		{"claude", NativeDelegationInput{Task: "review"}, ErrInvalidNativeDelegation},
		{"root", NativeDelegationInput{Task: "  "}, ErrInvalidNativeDelegation},
		{"root", NativeDelegationInput{Task: "review", PermissionMode: "auto"}, domain.ErrInvalidPermissionMode},
		{"missing", NativeDelegationInput{Task: "review"}, ErrSessionNotFound},
	} {
		if _, err := m.DelegateNative(ctx, tc.id, tc.input); !errors.Is(err, tc.err) {
			t.Errorf("%s %+v returned %v, want %v", tc.id, tc.input, err, tc.err)
		}
	}
	if len(factory.requests()) != 0 {
		t.Fatalf("invalid requests attached a runtime: %+v", factory.requests())
	}
}

func TestStartNativeChildCleansUpWorktreeWhenAttachFails(t *testing.T) {
	ctx := context.Background()
	m, repo, _, factory := newArchiveManager(t)
	parent, err := m.CreateSession(ctx, domain.AgentNative, "/source/project/sub")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/source/project"}
	worktrees := NewWorktrees(WorktreesConfig{Git: git, Root: "/data/worktrees"})
	factory.err = errors.New("model unavailable")
	_, err = m.StartNativeChild(ctx, parent.ID, NativeChildRequest{
		ThreadID: "native-task", Model: "openrouter:reviewer", PermissionMode: "read-only", Worktree: true,
	}, worktrees)
	if !errors.Is(err, factory.err) {
		t.Fatalf("launch error = %v", err)
	}
	requests := factory.requests()
	if len(requests) != 1 || !requests[0].Passive || requests[0].PermissionMode != "read-only" ||
		requests[0].Model != "openrouter:reviewer" || requests[0].Cwd == parent.Cwd {
		t.Fatalf("requests = %+v", requests)
	}
	rows, err := repo.List(ctx)
	if err != nil || len(rows) != 1 || len(git.added) != 1 || len(git.removed) != 1 || len(git.deletedBranches) != 1 {
		t.Fatalf("sessions %v, added %v, removed %v, deleted branches %v, err %v", rows, git.added, git.removed, git.deletedBranches, err)
	}
}

func TestStartNativeChildChecksCurrentParentPermissionsBeforeCreatingWorktree(t *testing.T) {
	for _, requested := range []string{"full-access", ""} {
		t.Run(requested, func(t *testing.T) {
			ctx := context.Background()
			m, repo, _, factory := newArchiveManager(t)
			parent, err := m.CreateSession(ctx, domain.AgentNative, "/project")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := m.SetPermissionMode(ctx, parent.ID, "read-only"); err != nil {
				t.Fatal(err)
			}
			git := &fakeGit{top: "/project"}
			worktrees := NewWorktrees(WorktreesConfig{Git: git, Root: "/data/worktrees"})
			_, err = m.StartNativeChild(ctx, parent.ID, NativeChildRequest{
				ThreadID: "native-task", Model: "openrouter:reviewer", PermissionMode: requested, Worktree: true,
			}, worktrees)
			if !errors.Is(err, domain.ErrInvalidPermissionMode) {
				t.Fatalf("launch error = %v", err)
			}
			rows, err := repo.List(ctx)
			if err != nil || len(rows) != 1 || len(git.added) != 0 || len(factory.requests()) != 0 {
				t.Fatalf("sessions %v, worktrees %v, attaches %v, err %v", rows, git.added, factory.requests(), err)
			}
		})
	}
}

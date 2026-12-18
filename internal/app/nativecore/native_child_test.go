package nativecore

import (
	"context"
	"errors"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type delegationTools struct {
	nativeTestTools
	delegate func(app.NativeDelegationInput, string) (domain.SessionSnapshot, error)
}

func (d *delegationTools) DelegateNative(_ context.Context, input app.NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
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
	tools := &delegationTools{delegate: func(input app.NativeDelegationInput, title string) (domain.SessionSnapshot, error) {
		saved, err := repo.Get(ctx, parent.ID)
		if err != nil || saved.NativeID != "journal" {
			t.Fatalf("parent journal was not saved: %+v, %v", saved, err)
		}
		want := app.NativeDelegationInput{Task: "Review the patch", Model: "openrouter:reviewer", PermissionMode: "auto", Worktree: true}
		if input != want || title != "Review the patch" {
			t.Fatalf("delegated %+v titled %q", input, title)
		}
		return child, nil
	}}
	factory.next = NewNativeRuntime(NativeRuntimeConfig{
		SessionID: parent.ID, Conversation: domain.Conversation{ID: "journal", Model: "openrouter:reviewer", Effort: "high"}, Tools: tools,
	})
	got, err := m.DelegateNative(ctx, parent.ID, app.NativeDelegationInput{Task: " Review the patch ", Worktree: true})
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
		input app.NativeDelegationInput
		err   error
	}{
		{"child", app.NativeDelegationInput{Task: "review"}, app.ErrInvalidNativeDelegation},
		{"archived", app.NativeDelegationInput{Task: "review"}, app.ErrInvalidNativeDelegation},
		{"claude", app.NativeDelegationInput{Task: "review"}, app.ErrInvalidNativeDelegation},
		{"root", app.NativeDelegationInput{Task: "  "}, app.ErrInvalidNativeDelegation},
		{"root", app.NativeDelegationInput{Task: "review", PermissionMode: "auto"}, domain.ErrInvalidPermissionMode},
		{"missing", app.NativeDelegationInput{Task: "review"}, app.ErrSessionNotFound},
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
	worktrees := app.NewWorktrees(app.WorktreesConfig{Git: git, Root: "/data/worktrees"})
	factory.err = errors.New("model unavailable")
	_, err = m.StartNativeChild(ctx, parent.ID, app.NativeChildRequest{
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
			worktrees := app.NewWorktrees(app.WorktreesConfig{Git: git, Root: "/data/worktrees"})
			_, err = m.StartNativeChild(ctx, parent.ID, app.NativeChildRequest{
				ThreadID: "native-task", Model: "openrouter:reviewer", PermissionMode: requested, Worktree: true, WorktreeApprovedInMode: "auto",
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

func TestStartNativeChildDiscardsWorktreeWhenSavingTheChildFails(t *testing.T) {
	ctx := t.Context()
	manager, repo, _, factory := newArchiveManager(t)
	parent, err := manager.CreateSession(ctx, domain.AgentNative, "/project")
	if err != nil {
		t.Fatal(err)
	}
	storeErr := errors.New("could not save child session")
	repo.saveErr = storeErr
	git := &fakeGit{top: "/project"}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Git: git, Root: "/data/worktrees"})
	_, err = manager.StartNativeChild(ctx, parent.ID, app.NativeChildRequest{ThreadID: "child", Worktree: true}, worktrees)
	if !errors.Is(err, storeErr) {
		t.Fatalf("delegation = %v, want %v", err, storeErr)
	}
	if len(git.added) != 1 || len(git.removed) != 1 || len(git.deletedBranches) != 1 || len(factory.requests()) != 0 {
		t.Fatalf("worktrees created %+v, removed %+v, branches %+v, runtimes %+v", git.added, git.removed, git.deletedBranches, factory.requests())
	}
}

func TestStartNativeChildPreservesWorktreeIfTheFailedSessionCannotBeDeleted(t *testing.T) {
	ctx := t.Context()
	manager, repo, _, factory := newArchiveManager(t)
	parent, err := manager.CreateSession(ctx, domain.AgentNative, "/project")
	if err != nil {
		t.Fatal(err)
	}
	factory.err = errors.New("could not attach to child")
	repo.eraseErr = errors.New("could not erase child session")
	git := &fakeGit{top: "/project"}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Git: git, Root: "/data/worktrees"})
	_, err = manager.StartNativeChild(ctx, parent.ID, app.NativeChildRequest{ThreadID: "child", Worktree: true}, worktrees)
	if !errors.Is(err, factory.err) || !errors.Is(err, repo.eraseErr) {
		t.Fatalf("delegation = %v, want attachment and rollback errors", err)
	}
	rows, err := repo.List(ctx)
	if err != nil || len(rows) != 2 || rows[1].ParentID != parent.ID || rows[1].Worktree == nil ||
		len(git.added) != 1 || len(git.removed) != 0 || len(git.deletedBranches) != 0 {
		t.Fatalf("recoverable child = %+v, created %+v, removed %+v, branches %+v, err %v", rows, git.added, git.removed, git.deletedBranches, err)
	}
}

type nativeChildCancellingGit struct {
	*fakeGit
	cancel context.CancelFunc
}

func (g nativeChildCancellingGit) AddWorktree(ctx context.Context, repo, path, branch string) (domain.Worktree, error) {
	g.cancel()
	if err := ctx.Err(); err != nil {
		return domain.Worktree{}, err
	}
	return g.fakeGit.AddWorktree(ctx, repo, path, branch)
}

func TestStartNativeChildRollsBackWhenCancelledDuringWorktreeCreation(t *testing.T) {
	manager, repo, _, factory := newArchiveManager(t)
	parent, err := manager.CreateSession(t.Context(), domain.AgentNative, "/project")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	git := nativeChildCancellingGit{fakeGit: &fakeGit{top: "/project"}, cancel: cancel}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Git: git, Root: "/data/worktrees"})
	input := app.NativeChildRequest{ThreadID: "child", Worktree: true}
	if _, err := manager.StartNativeChild(ctx, parent.ID, input, worktrees); !errors.Is(err, context.Canceled) {
		t.Fatalf("delegation after Git starts = %v", err)
	}
	if _, err := manager.StartNativeChild(ctx, parent.ID, input, worktrees); !errors.Is(err, context.Canceled) {
		t.Fatalf("delegation with an already cancelled context = %v", err)
	}
	rows, err := repo.List(t.Context())
	if err != nil || len(rows) != 1 || len(git.added) != 1 || len(git.removed) != 1 ||
		len(git.deletedBranches) != 1 || len(factory.requests()) != 0 {
		t.Fatalf("sessions %+v, worktrees created %+v, removed %+v, branches %+v, attaches %+v, err %v",
			rows, git.added, git.removed, git.deletedBranches, factory.requests(), err)
	}
}

func TestStartNativeChildDoesNotAttachWhenGitCannotCreateItsWorktree(t *testing.T) {
	ctx := t.Context()
	manager, repo, _, factory := newArchiveManager(t)
	parent, err := manager.CreateSession(ctx, domain.AgentNative, "/project")
	if err != nil {
		t.Fatal(err)
	}
	gitErr := errors.New("could not create the worktree")
	git := &fakeGit{top: "/project", addErr: gitErr}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Git: git, Root: "/data/worktrees"})
	input := app.NativeChildRequest{ThreadID: "child", Worktree: true}
	if _, err := manager.StartNativeChild(ctx, parent.ID, input, worktrees); !errors.Is(err, gitErr) {
		t.Fatalf("delegation = %v, want %v", err, gitErr)
	}
	rows, err := repo.List(ctx)
	if err != nil || len(rows) != 1 || len(factory.requests()) != 0 || len(git.removed) != 0 {
		t.Fatalf("sessions %+v, runtime attaches %+v, removed %+v, err %v", rows, factory.requests(), git.removed, err)
	}
}

func TestStartNativeChildResolvesPermissionInheritance(t *testing.T) {
	for _, tc := range []struct{ parent, requested, want string }{
		{parent: "read-only", want: "read-only"},
		{parent: "auto", want: "auto"},
		{parent: "full-access", want: "full-access"},
		{parent: "full-access", requested: "read-only", want: "read-only"},
		{parent: "full-access", requested: "auto", want: "auto"},
		{},
	} {
		t.Run(tc.parent+"/"+tc.requested, func(t *testing.T) {
			ctx := t.Context()
			manager, repo, _, factory := newArchiveManager(t)
			parent, err := manager.CreateSession(ctx, domain.AgentNative, "/project")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = manager.SetPermissionMode(ctx, parent.ID, tc.parent); err != nil {
				t.Fatal(err)
			}
			factory.next = newFakeRuntime("child-thread")
			child, err := manager.StartNativeChild(ctx, parent.ID, app.NativeChildRequest{ThreadID: "child-thread", PermissionMode: tc.requested}, nil)
			if err != nil {
				t.Fatal(err)
			}
			requests := factory.requests()
			if len(requests) != 1 || requests[0].PermissionMode != tc.want || child.PermissionMode != tc.want {
				t.Fatalf("child mode %q, requests %+v, want %q", child.PermissionMode, requests, tc.want)
			}
			saved, err := repo.Get(ctx, child.ID)
			if err != nil || saved.PermissionMode != tc.want {
				t.Fatalf("saved mode %q, err %v, want %q", saved.PermissionMode, err, tc.want)
			}
		})
	}
}

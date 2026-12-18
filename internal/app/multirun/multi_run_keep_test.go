package multirun

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type keepGitTest struct {
	*multiRunGitTest
	events     []string
	fail       string
	branchErr  error
	onSnapshot func(domain.Worktree)
}

func (g *keepGitTest) SnapshotForCleanup(_ context.Context, wt domain.Worktree, _ string) (string, error) {
	g.events = append(g.events, "snapshot "+wt.Path)
	if wt.Path == g.fail {
		return "", errors.New("snapshot failed")
	}
	if g.onSnapshot != nil {
		g.onSnapshot(wt)
	}
	return "head", nil
}

func (g *keepGitTest) DeleteSnapshotBranch(_ context.Context, wt domain.Worktree, head string) error {
	g.events = append(g.events, "branch "+wt.Path+" "+head)
	return g.branchErr
}

func TestKeepMultiRunResultPreservesSharedAndFailedWorktrees(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	rawGit := &fakeGit{top: "/repo"}
	git := &keepGitTest{multiRunGitTest: &multiRunGitTest{git: rawGit}}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: manager, Git: rawGit, Root: "/trees"})
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, reasoningRunSessions{manager}, worktrees, git, multiRunHistory{}, nil)
	group := MultiRun{ID: "comparison", Name: "Compare", Cwd: "/repo", Base: "pinned"}
	var candidates []domain.SessionSnapshot
	for _, name := range []string{"winner", "cleaned", "shared", "failed"} {
		candidate, err := runs.createRunSession(group.Cwd, group.Base, name)
		if err != nil {
			t.Fatal(err)
		}
		candidates = append(candidates, candidate)
		group.Runs = append(group.Runs, MultiRunEntry{Status: "launched", SessionID: candidate.ID})
	}
	winner, cleaned, shared, failed := candidates[0], candidates[1], candidates[2], candidates[3]
	if _, err := manager.CreateSession(ctx, domain.AgentNative, shared.Cwd+"/subfolder"); err != nil {
		t.Fatal(err)
	}
	git.fail = failed.Cwd
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	if err := runs.KeepMember(ctx, group.ID, winner.ID); err != nil {
		t.Fatal(err)
	}
	var latest MultiRun
	eventually(t, "cleanup results persisted", func() bool {
		latest, _ = runs.Detail(ctx, group.ID)
		return latest.KeepStatus == "partial" && !latest.Updating
	})
	if latest.KeptSessionID != winner.ID || len(latest.Cleanup) != 3 || latest.Cleanup[0].Status != "removed" ||
		latest.Cleanup[0].SnapshotRef == "" || latest.Cleanup[1].Status != "shared" ||
		latest.Cleanup[2].Status != "failed" || !strings.Contains(latest.Cleanup[2].Error, "snapshot failed") {
		t.Fatalf("cleanup result %+v", latest.Cleanup)
	}
	for i, candidate := range candidates {
		snap, err := manager.GetSession(ctx, candidate.ID)
		wantArchived, wantRemoved := i == 1 || i == 2, i == 1
		if err != nil || snap.ArchivedAt.IsZero() == wantArchived || snap.Worktree == nil || snap.Worktree.Removed != wantRemoved {
			t.Fatalf("session %d after cleanup: %+v, %v", i, snap, err)
		}
	}
	if len(rawGit.removed) != 1 || rawGit.removed[0].Path != cleaned.Cwd ||
		len(git.events) != 3 || git.events[0] != "snapshot "+cleaned.Cwd || git.events[1] != "branch "+cleaned.Cwd+" head" ||
		git.events[2] != "snapshot "+failed.Cwd {
		t.Fatalf("cleanup operations %v, removed %v", git.events, rawGit.removed)
	}

	git.fail = ""
	if err := runs.KeepMember(ctx, group.ID, winner.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "retry completes cleanup", func() bool {
		latest, _ = runs.Detail(ctx, group.ID)
		return latest.KeepStatus == "complete" && !latest.Updating
	})
	if len(rawGit.removed) != 2 || rawGit.removed[1].Path != failed.Cwd || latest.Cleanup[0].SnapshotRef == "" ||
		latest.Cleanup[1].Status != "shared" || latest.Cleanup[2].Status != "removed" {
		t.Fatalf("retry removed a settled member or lost a snapshot: %+v, %v", latest.Cleanup, rawGit.removed)
	}
}

func TestKeepRetriesBranchDeletionAndProtectsNewlySharedCheckout(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	rawGit := &fakeGit{top: "/repo"}
	git := &keepGitTest{multiRunGitTest: &multiRunGitTest{git: rawGit}, branchErr: errors.New("branch in use")}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: manager, Git: rawGit, Root: "/trees"})
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, reasoningRunSessions{manager}, worktrees, git, multiRunHistory{}, nil)
	group := MultiRun{ID: "comparison", Name: "Compare", Cwd: "/repo", Base: "pinned",
		Fusions: []FusionEntry{{ID: "auto", Automatic: true, MultiRunEntry: MultiRunEntry{Status: "waiting"}}}}
	var candidates []domain.SessionSnapshot
	for _, name := range []string{"winner", "other", "sharing"} {
		candidate, err := runs.createRunSession(group.Cwd, group.Base, name)
		if err != nil {
			t.Fatal(err)
		}
		candidates = append(candidates, candidate)
		group.Runs = append(group.Runs, MultiRunEntry{Status: "launched", SessionID: candidate.ID})
	}
	git.onSnapshot = func(wt domain.Worktree) {
		if wt.Path == candidates[2].Cwd {
			if _, err := manager.CreateSession(ctx, domain.AgentNative, wt.Path+"/new-user"); err != nil {
				t.Error(err)
			}
		}
	}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	runs.active["auto"] = true
	if err := runs.KeepMember(ctx, group.ID, candidates[0].ID); err != nil {
		t.Fatal(err)
	}
	var latest MultiRun
	eventually(t, "interrupted branch cleanup", func() bool {
		latest, _ = runs.Detail(ctx, group.ID)
		return latest.KeepStatus == "partial" && !latest.Updating
	})
	if len(latest.Fusions) > 0 || runs.autoFusionActive("auto") || latest.Cleanup[0].Status != "failed" ||
		latest.Cleanup[0].SnapshotRef == "" || latest.Cleanup[1].Status != "shared" || len(rawGit.removed) != 1 {
		t.Fatalf("unexpected cleanup outcome: %+v, removed %v", latest.Cleanup, rawGit.removed)
	}
	if err := runs.AddMember(ctx, group.ID, 0, MultiRunChoice{Model: "test:reasoning"}); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("a chosen result allowed a new run: %v", err)
	}
	if _, err := runs.Fuse(ctx, group.ID, FusionInput{Model: "test:reasoning", Sources: []domain.SessionID{candidates[0].ID, candidates[1].ID}}); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("a chosen result allowed Fusion: %v", err)
	}
	ref := latest.Cleanup[0].SnapshotRef
	git.branchErr = nil
	if err := runs.KeepMember(ctx, group.ID, candidates[0].ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "branch cleanup retried", func() bool {
		latest, _ = runs.Detail(ctx, group.ID)
		return latest.KeepStatus == "complete" && !latest.Updating
	})
	if len(rawGit.removed) != 1 || len(git.events) != 4 || latest.Cleanup[0].SnapshotRef != ref || latest.Cleanup[0].Status != "removed" {
		t.Fatalf("retry repeated the snapshot or removal: %+v, %v", latest.Cleanup, git.events)
	}
}

func TestKeepRejectsForeignOrUnfinishedSelection(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	rawGit := &fakeGit{top: "/repo"}
	git := &keepGitTest{multiRunGitTest: &multiRunGitTest{git: rawGit}}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: manager, Git: rawGit, Root: "/trees"})
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, reasoningRunSessions{manager}, worktrees, git, multiRunHistory{}, nil)
	if err := runs.KeepMember(ctx, "missing", "session"); !errors.Is(err, ErrMultiRunNotFound) {
		t.Fatalf("missing group: %v", err)
	}
	group := MultiRun{ID: "compare", Cwd: "/repo", Base: "pinned"}
	source, err := runs.createRunSession(group.Cwd, group.Base, "source")
	if err != nil {
		t.Fatal(err)
	}
	group.Runs = []MultiRunEntry{{Status: "queued", SessionID: source.ID}}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.SessionID{"foreign", "", source.ID} {
		if err := runs.KeepMember(ctx, group.ID, id); !errors.Is(err, ErrInvalidMultiRun) {
			t.Fatalf("invalid selection %q: %v", id, err)
		}
	}
	group.Runs[0].Status = "launched"
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	if err := runs.KeepMember(ctx, group.ID, source.ID); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("accepted a group with no other members: %v", err)
	}
	if err := NewMultiRuns(ctx, repo, manager, nil, nil, nil, nil).KeepMember(ctx, group.ID, source.ID); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("accepted unavailable cleanup: %v", err)
	}
}

func TestInterruptedCleanupStillReportsAndNeverRemovesProjectFolder(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	rawGit := &fakeGit{top: "/repo"}
	git := &keepGitTest{multiRunGitTest: &multiRunGitTest{git: rawGit}}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: manager, Git: rawGit, Root: "/trees"})
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, reasoningRunSessions{manager}, worktrees, git, multiRunHistory{}, nil)
	winner, err := runs.createRunSession("/repo", "pinned", "winner")
	if err != nil {
		t.Fatal(err)
	}
	project, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SetWorktree(ctx, project.ID, &domain.Worktree{Path: "/repo", Repo: "/repo", Branch: "chamber/name", Base: "pinned"}); err != nil {
		t.Fatal(err)
	}
	plain, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	group := MultiRun{ID: "compare", Cwd: "/repo", Base: "pinned", KeptSessionID: winner.ID, KeepStatus: "running",
		Runs:    []MultiRunEntry{{Status: "launched", SessionID: winner.ID}},
		Cleanup: []MultiRunCleanup{{SessionID: project.ID}, {SessionID: "gone"}, {SessionID: plain.ID}}}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	detail, err := runs.Detail(ctx, group.ID)
	if err != nil || detail.KeepStatus != "partial" || detail.Updating {
		t.Fatalf("interrupted queue looked live: %+v, %v", detail, err)
	}
	if err := runs.KeepMember(ctx, group.ID, winner.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "safe partial cleanup after restart", func() bool {
		detail, _ = runs.Detail(ctx, group.ID)
		return detail.KeepStatus == "partial" && detail.Cleanup[2].Status == "archived" && !detail.Updating
	})
	if len(rawGit.removed) != 0 || detail.Cleanup[0].Status != "failed" || detail.Cleanup[1].Status != "gone" {
		t.Fatalf("unsafe worktree cleanup: %+v, %v", detail.Cleanup, rawGit.removed)
	}
}

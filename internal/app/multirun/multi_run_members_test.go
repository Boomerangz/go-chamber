package multirun

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestAutomaticFusionWaitsForAddedMemberAndOmitsDetachedMember(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager, _, bus, factory := newArchiveManager(t)
	first, second, added := newFakeRuntime("first"), newFakeRuntime("second"), newFakeRuntime("added")
	factory.runtimes = []*fakeRuntime{first, second, added, newFakeRuntime("judge")}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, reasoningRunSessions{manager}, nil, nil, multiRunBusHistory{bus}, nil)
	choice := MultiRunChoice{Model: "test:reasoning"}
	group, err := runs.Start(ctx, MultiRunInput{Name: "Compare", Cwd: "/repo", Prompt: "Task",
		Choices: []MultiRunChoice{choice, choice}, AutoFusionModel: choice.Model})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "initial dispatch", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && !group.Updating && group.Runs[1].Status == "launched"
	})
	if err := runs.AddMember(ctx, group.ID, 0, choice); err != nil {
		t.Fatal(err)
	}
	eventually(t, "dispatch after adding", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && !group.Updating && len(group.Runs) == 3 && group.Runs[2].Status == "launched"
	})
	firstID, secondID, addedID := group.Runs[0].SessionID, group.Runs[1].SessionID, group.Runs[2].SessionID
	first.events <- domain.Event{SessionID: firstID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "first answer"}}
	second.events <- domain.Event{SessionID: secondID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "detached answer"}}
	eventually(t, "first two answers", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Runs[0].Ready && group.Runs[1].Ready
	})
	time.Sleep(400 * time.Millisecond)
	if len(factory.requests()) != 3 {
		t.Fatal("automatic Fusion ran before the added member finished")
	}
	if err := runs.ChangeMember(ctx, group.ID, secondID, "detach"); err != nil {
		t.Fatal(err)
	}
	added.events <- domain.Event{SessionID: addedID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "added answer"}}
	eventually(t, "automatic Fusion of current members", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Fusions[0].Status == "launched"
	})
	if !slices.Equal(group.Fusions[0].Sources, []domain.SessionID{firstID, addedID}) {
		t.Fatalf("Fusion sources %+v", group.Fusions[0].Sources)
	}
}

func TestMultiRunAddsAModelToTheChosenVariantAndLeavesItsWorktree(t *testing.T) {
	ctx := context.Background()
	manager, _, bus, factory := newArchiveManager(t)
	factory.runtimes = []*fakeRuntime{newFakeRuntime("extra")}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	git := &fusionGitTest{multiRunGitTest: &multiRunGitTest{git: &fakeGit{top: "/repo"}}}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: manager, Git: git.git, Root: "/trees"})
	runs := NewMultiRuns(ctx, repo, reasoningRunSessions{manager}, worktrees, git, nil, nil)
	group := MultiRun{ID: "comparison", Name: "Compare", Cwd: "/repo", Base: "pinned",
		Prompts: []string{"first task", "second task"},
		Runs:    []MultiRunEntry{{Model: "test:first", Variant: 1, Status: "failed"}, {Model: "test:reasoning", Variant: 2, Status: "failed"}},
		Fusions: []FusionEntry{{ID: "earlier", MultiRunEntry: MultiRunEntry{Status: "failed"}}}}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	if err := runs.AddMember(ctx, group.ID, 0, MultiRunChoice{Model: "test:reasoning"}); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("invalid variant: %v", err)
	}
	if err := runs.AddMember(ctx, group.ID, 2, MultiRunChoice{Model: "test:reasoning", Effort: "low"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the added attempt launched", func() bool {
		var err error
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && len(group.Runs) == 3 && group.Runs[2].Status == "launched" && !group.Updating
	})
	added := group.Runs[2]
	if added.Attempt != 2 || added.Variant != 2 || added.Session.Worktree == nil || added.Session.Worktree.Base != group.Base ||
		added.Session.Effort != "low" || multiRunUserPrompt(bus, added.SessionID) != "second task" || group.Fusions[0].ID != "earlier" {
		t.Fatalf("added run %+v or group %+v", added, group)
	}
	if err := runs.ChangeMember(ctx, group.ID, "other", "detach"); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("unrelated session could leave the group: %v", err)
	}
	if err := runs.ChangeMember(ctx, group.ID, added.SessionID, "detach"); err != nil {
		t.Fatal(err)
	}
	detail, err := runs.Detail(ctx, group.ID)
	if err != nil || len(detail.Runs) != 2 {
		t.Fatalf("detached run rejoined the group: %+v, %v", detail, err)
	}
	session, err := manager.GetSession(ctx, added.SessionID)
	if err != nil || session.Worktree == nil || session.Worktree.Path != added.Session.Worktree.Path || session.Title != group.Name ||
		!session.ArchivedAt.IsZero() || multiRunUserPrompt(bus, added.SessionID) != "second task" {
		t.Fatalf("detaching changed the session or its worktree: %+v, %v", session, err)
	}
}

func TestMultiRunArchivesOneSessionAndShowsItAgainAfterRestore(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, reasoningRunSessions{manager}, nil, nil, multiRunHistory{}, nil)
	group := MultiRun{ID: "comparison", Fusions: []FusionEntry{{ID: "judge", MultiRunEntry: MultiRunEntry{SessionID: source.ID, Status: "launched"}}}}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	if err := runs.ChangeMember(ctx, group.ID, source.ID, "archive"); err != nil {
		t.Fatal(err)
	}
	detail, err := runs.Detail(ctx, group.ID)
	if err != nil || len(detail.Fusions) != 0 {
		t.Fatalf("archived member remained visible: %+v, %v", detail, err)
	}
	if _, err := manager.UnarchiveSession(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	detail, err = runs.Detail(ctx, group.ID)
	if err != nil || len(detail.Fusions) != 1 || detail.Fusions[0].SessionID != source.ID {
		t.Fatalf("restored member wasn't visible: %+v, %v", detail, err)
	}
}

func TestMultiRunAddRespectsActiveLaunchesAndAllowsReplacingFailedDispatch(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	factory.runtimes = []*fakeRuntime{newFakeRuntime("added")}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, reasoningRunSessions{manager}, nil, nil, nil, nil)
	choice := MultiRunChoice{Model: "test:reasoning"}
	group := MultiRun{ID: "compare", Name: "Compare", Cwd: "/repo", Prompt: "Task",
		Runs: append(slices.Repeat([]MultiRunEntry{{Status: "launched"}}, maxRunsPerVariant-1), MultiRunEntry{
			Model: "test:missing", Status: "failed", Error: "Model unavailable",
		})}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	runs.active[group.ID] = true
	if err := runs.AddMember(ctx, group.ID, 0, choice); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("added while another launch was running: %v", err)
	}
	runs.finish(group.ID)
	if err := runs.AddMember(ctx, "missing", 0, choice); !errors.Is(err, ErrMultiRunNotFound) {
		t.Fatalf("wrong missing group error: %v", err)
	}
	if err := runs.AddMember(ctx, group.ID, 0, MultiRunChoice{}); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("allowed an empty model: %v", err)
	}
	if err := runs.AddMember(ctx, group.ID, 0, choice); err != nil {
		t.Fatalf("a failed dispatch occupied a run slot: %v", err)
	}
	eventually(t, "replacement dispatched", func() bool {
		latest, err := runs.Detail(ctx, group.ID)
		return err == nil && !latest.Updating && latest.Runs[maxRunsPerVariant].Status == "launched"
	})
	if err := runs.AddMember(ctx, group.ID, 0, choice); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("allowed more than five sessions: %v", err)
	}
}

func TestAutomaticFusionStillWaitsForAnInterruptedMembersActiveGoal(t *testing.T) {
	ctx := context.Background()
	manager, _, bus, factory := newArchiveManager(t)
	runtime := newFakeRuntime("interrupted")
	factory.runtimes = []*fakeRuntime{runtime}
	session, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.SendMessage(ctx, session.ID, "Task"); err != nil {
		t.Fatal(err)
	}
	goal, err := domain.NewGoal("Finish work")
	if err != nil {
		t.Fatal(err)
	}
	runtime.events <- domain.Event{SessionID: session.ID, Type: domain.EventGoal, Goal: goal}
	runtime.events <- domain.Event{SessionID: session.ID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{InterruptionReason: domain.ExitCrashed, IsError: true}}
	eventually(t, "interrupted session with an active goal", func() bool {
		snapshot, err := manager.GetSession(ctx, session.ID)
		return err == nil && snapshot.Status == domain.StatusInterrupted && snapshot.Goal.Active()
	})
	service := NewMultiRuns(ctx, nil, reasoningRunSessions{manager}, nil, nil, multiRunBusHistory{bus}, nil)
	member := []MultiRunEntry{{SessionID: session.ID, Status: "launched"}}
	if _, waiting, err := service.autoFusionSources(member); err != nil || !waiting {
		t.Fatalf("interrupted member still had an active goal: waiting %t, %v", waiting, err)
	}
	if _, err := manager.ArchiveSession(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, waiting, err := service.autoFusionSources(member); err != nil || waiting {
		t.Fatalf("archived member still blocked the group: waiting %t, %v", waiting, err)
	}
}

package multirun

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type multiRunBusHistory struct{ bus *fakeBus }

func (h multiRunBusHistory) HistoryPage(_ context.Context, id domain.SessionID, _ domain.Seq, _ int) (app.HistoryPage, error) {
	var page app.HistoryPage
	for _, event := range h.bus.snapshot() {
		if event.SessionID == id {
			page.Events = append(page.Events, event)
		}
	}
	return page, nil
}

func TestAutoFusionWaitsForFinalRepliesAndLaunchesOnce(t *testing.T) {
	manager, _, bus, factory := newArchiveManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, second, judge := newFakeRuntime("first"), newFakeRuntime("second"), newFakeRuntime("judge")
	factory.runtimes = []*fakeRuntime{first, second, judge}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager, additional: true}, nil, nil, multiRunBusHistory{bus}, nil)
	group, err := runs.Start(ctx, MultiRunInput{Name: "Auto compare", Cwd: "/repo", Prompt: "Compare", Models: []string{"test:first", "test:second"}, AutoFusionModel: "test:second"})
	if err != nil || len(group.Fusions) != 1 || group.Fusions[0].Status != "waiting" {
		t.Fatalf("start = %+v, %v", group, err)
	}
	eventually(t, "member launches", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Runs[0].Status == "launched" && group.Runs[1].Status == "launched"
	})
	busy, idle := 1, 0
	firstID, secondID := group.Runs[0].SessionID, group.Runs[1].SessionID
	first.events <- domain.Event{SessionID: firstID, Type: domain.EventBackgroundWork, BackgroundCount: &busy}
	first.events <- domain.Event{SessionID: firstID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "preliminary reply"}}
	goal, err := domain.NewGoal("continue researching")
	if err != nil {
		t.Fatal(err)
	}
	second.events <- domain.Event{SessionID: secondID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "second reply"}}
	eventually(t, "both turns ended but background work remains", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Runs[0].Reply != "" && group.Runs[1].Reply != "" &&
			group.Runs[0].Session.BackgroundTasks == 1
	})
	time.Sleep(400 * time.Millisecond)
	if len(factory.requests()) != 2 {
		t.Fatal("judge launched while a child was still working")
	}
	second.events <- domain.Event{SessionID: secondID, Type: domain.EventGoal, Goal: goal}
	eventually(t, "goal active", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Runs[1].Session.Goal.Active()
	})
	first.events <- domain.Event{SessionID: firstID, Type: domain.EventTurnStarted}
	first.events <- domain.Event{SessionID: firstID, Type: domain.EventBackgroundWork, BackgroundCount: &idle}
	first.events <- domain.Event{SessionID: firstID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "final reply with child result"}}
	eventually(t, "parent's final reply", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Runs[0].Ready && group.Runs[0].Reply == "final reply with child result"
	})
	time.Sleep(400 * time.Millisecond)
	if len(factory.requests()) != 2 {
		t.Fatal("judge launched while a goal was still active")
	}
	second.events <- domain.Event{SessionID: secondID, Type: domain.EventGoal}
	eventually(t, "single automatic fusion", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Fusions[0].Status == "launched"
	})
	if len(group.Fusions) != 1 || !group.Fusions[0].Automatic || len(group.Fusions[0].Sources) != 2 {
		t.Fatalf("fusion %+v", group.Fusions)
	}
	var prompt string
	for _, event := range bus.snapshot() {
		if event.SessionID == group.Fusions[0].SessionID && event.Item != nil && event.Item.Kind == domain.ItemUserMessage {
			prompt = event.Item.Text
		}
	}
	if !strings.Contains(prompt, "final reply with child result") || !strings.Contains(prompt, "second reply") ||
		strings.Contains(prompt, "preliminary reply") || len(factory.requests()) != 3 || factory.requests()[2].Model != "test:second" {
		t.Fatalf("prompt %q, starts %+v", prompt, factory.requests())
	}
}

func TestAutoFusionHandlesLanesWithoutAnAnswer(t *testing.T) {
	for _, withAnswer := range []bool{true, false} {
		t.Run(map[bool]string{true: "one answer", false: "no answers"}[withAnswer], func(t *testing.T) {
			manager, _, bus, factory := newArchiveManager(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			first, second, judge := newFakeRuntime("first"), newFakeRuntime("second"), newFakeRuntime("judge")
			factory.runtimes = []*fakeRuntime{first, second, judge}
			repo := &multiRunMemory{groups: map[string]MultiRun{}}
			runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager, additional: true}, nil, nil, multiRunBusHistory{bus}, nil)
			group, err := runs.Start(ctx, MultiRunInput{Name: "Compare", Cwd: "/repo", Prompt: "Compare", Models: []string{"test:first", "test:second"}, AutoFusionModel: "test:first"})
			if err != nil {
				t.Fatal(err)
			}
			eventually(t, "member launches", func() bool {
				group, err = runs.Detail(ctx, group.ID)
				return err == nil && group.Runs[0].Status == "launched" && group.Runs[1].Status == "launched"
			})
			second.events <- domain.Event{SessionID: group.Runs[1].SessionID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{IsError: true, Error: "provider failed"}}
			result := &domain.TurnResult{}
			if withAnswer {
				result.Text = "the only answer"
			}
			first.events <- domain.Event{SessionID: group.Runs[0].SessionID, Type: domain.EventTurnEnded, Result: result}
			eventually(t, "automatic fusion decided", func() bool {
				group, err = runs.Detail(ctx, group.ID)
				return err == nil && len(group.Fusions) == 1 && group.Fusions[0].Status != "waiting" && group.Fusions[0].Status != "queued"
			})
			fusion := group.Fusions[0]
			if withAnswer {
				if fusion.Status != "launched" || len(fusion.Sources) != 1 || fusion.Sources[0] != group.Runs[0].SessionID {
					t.Fatalf("single source %+v", fusion)
				}
			} else if fusion.Status != "failed" || !strings.Contains(fusion.Error, "no completed replies") || len(factory.requests()) != 2 {
				t.Fatalf("empty sources %+v, starts %+v", fusion, factory.requests())
			}
		})
	}
}

func TestManualFusionSupersedesAutomaticWaitAndRestartLeavesItInterrupted(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	factory.runtimes = []*fakeRuntime{newFakeRuntime("judge")}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	sessions := multiRunSessions{Manager: manager, additional: true}
	runs := NewMultiRuns(ctx, repo, sessions, nil, nil, multiRunHistory{}, nil)
	auto := FusionEntry{ID: "scheduled", Automatic: true, MultiRunEntry: MultiRunEntry{Model: "test:second", Status: "waiting"}}
	group := MultiRun{ID: "comparison", Name: "Compare", Cwd: "/repo", Prompt: "Compare", Fusions: []FusionEntry{auto}}
	var ids []domain.SessionID
	for range 2 {
		source, err := manager.CreateSession(ctx, domain.AgentNative, group.Cwd)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, source.ID)
		group.Runs = append(group.Runs, MultiRunEntry{SessionID: source.ID, Status: "launched"})
	}
	if err := repo.SaveMultiRun(ctx, group); err != nil {
		t.Fatal(err)
	}
	detail, err := runs.Detail(ctx, group.ID)
	if err != nil || detail.Fusions[0].Status != "failed" || !strings.Contains(detail.Fusions[0].Error, "server restart") {
		t.Fatalf("restart detail %+v, %v", detail.Fusions, err)
	}
	// Restore the live flag to exercise a manual request racing an automatic claim.
	runs.active[auto.ID] = true
	manual, err := runs.Fuse(ctx, group.ID, FusionInput{Model: "test:first", Sources: ids})
	if err != nil {
		t.Fatal(err)
	}
	auto.Status = "queued"
	if err := runs.saveFusion(group.ID, auto); !errors.Is(err, ErrMultiRunNotFound) {
		t.Fatalf("superseded automatic fusion claimed: %v", err)
	}
	if runs.autoFusionActive(auto.ID) {
		t.Fatal("superseded automatic worker still active")
	}
	eventually(t, "manual fusion launched", func() bool {
		detail, err = runs.Detail(ctx, group.ID)
		return err == nil && len(detail.Fusions) == 1 && detail.Fusions[0].ID == manual.ID && detail.Fusions[0].Status == "launched"
	})
}

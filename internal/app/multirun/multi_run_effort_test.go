package multirun

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type reasoningRunSessions struct{ *app.Manager }

func (reasoningRunSessions) Models(context.Context, domain.AgentKind) ([]app.ModelInfo, error) {
	return []app.ModelInfo{{ID: "test:reasoning", Efforts: []string{"low", "high"}}}, nil
}

func TestMultiRunKeepsPerAttemptEffortAndPassesItToFusion(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager, _, bus, factory := newArchiveManager(t)
	first, second := newFakeRuntime("low"), newFakeRuntime("high")
	factory.runtimes = []*fakeRuntime{first, second, newFakeRuntime("judge")}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, reasoningRunSessions{manager}, nil, nil, multiRunBusHistory{bus}, nil)
	group, err := runs.Start(ctx, MultiRunInput{Name: "Compare", Cwd: "/repo", Prompt: "task", Choices: []MultiRunChoice{
		{Model: "test:reasoning", Effort: "low"},
		{Model: "test:reasoning", Effort: "high"},
		{Model: "test:reasoning", Effort: "unavailable"},
	}, AutoFusionModel: "test:reasoning", AutoFusionEffort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "launch outcomes", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Runs[2].Status == "failed"
	})
	if group.Runs[2].SessionID != "" || !strings.Contains(group.Runs[2].Error, "effort") {
		t.Fatalf("unsupported effort was dispatched: %+v", group.Runs[2])
	}
	for i, runtime := range []*fakeRuntime{first, second} {
		run := group.Runs[i]
		if run.Attempt != i+1 || run.Session == nil || run.Session.Effort != run.Effort {
			t.Fatalf("attempt %d: %+v", i, run)
		}
		runtime.events <- domain.Event{Type: domain.EventTurnEnded, SessionID: run.SessionID, Result: &domain.TurnResult{Text: run.Effort + " answer"}}
	}
	eventually(t, "automatic judge launched", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Fusions[0].Status == "launched"
	})
	seen := factory.requests()
	if len(seen) != 3 || seen[0].Effort != "low" || seen[1].Effort != "high" || seen[2].Effort != "high" {
		t.Fatalf("runtime requests %+v", seen)
	}
	manifest := multiRunUserPrompt(bus, group.Fusions[0].SessionID)
	for _, fragment := range []string{`"effort":"low","reply":"low answer"`, `"effort":"high","reply":"high answer"`} {
		if !strings.Contains(manifest, fragment) {
			t.Fatalf("judge missing %s in %s", fragment, manifest)
		}
	}
	_, err = runs.Fuse(ctx, group.ID, FusionInput{Model: "test:reasoning", Effort: "unavailable",
		Sources: []domain.SessionID{group.Runs[0].SessionID, group.Runs[1].SessionID}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "unsupported judge effort rejected", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Fusions[1].Status == "failed"
	})
	if group.Fusions[1].SessionID != "" || !strings.Contains(group.Fusions[1].Error, "effort") || len(factory.requests()) != 3 {
		t.Fatalf("invalid judge was dispatched: %+v", group.Fusions[1])
	}
}

func TestMultiRunLimitsAttemptsPerPrompt(t *testing.T) {
	model := MultiRunChoice{Model: "test:first", Effort: "low"}
	first := MultiRunVariant{Prompt: "first", Choices: slices.Repeat([]MultiRunChoice{model}, 5)}
	second := MultiRunVariant{Prompt: "second", Choices: []MultiRunChoice{model}}
	var group MultiRun
	if err := group.assignRuns(MultiRunInput{Variants: []MultiRunVariant{first, second}}); err != nil || len(group.Runs) != 6 {
		t.Fatalf("group of six attempts: %+v, %v", group, err)
	}
	if group.Runs[4].Attempt != 5 || group.Runs[5].Attempt != 0 || group.Runs[5].Variant != 2 {
		t.Fatalf("attempt numbering across variants: %+v", group.Runs)
	}
	first.Choices = append(first.Choices, model)
	if err := (&MultiRun{}).assignRuns(MultiRunInput{Variants: []MultiRunVariant{first, second}}); err == nil {
		t.Fatal("accepted a sixth attempt on one prompt")
	}
}

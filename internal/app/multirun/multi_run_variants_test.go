package multirun

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestMultiRunVariantsCanUseTheSameModelAndKeepTheirPromptsInFusion(t *testing.T) {
	ctx := context.Background()
	manager, _, bus, factory := newArchiveManager(t)
	first, second := newFakeRuntime("first"), newFakeRuntime("second")
	factory.runtimes = []*fakeRuntime{first, second, newFakeRuntime("third"), newFakeRuntime("judge")}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager, additional: true}, nil, nil, multiRunBusHistory{bus}, nil)
	group, err := runs.Start(ctx, MultiRunInput{Name: "Compare", Cwd: "/repo", Variants: []MultiRunVariant{
		{Prompt: "Prefer a simple design", Models: []string{"test:first"}},
		{Prompt: "Prefer an extensible design", Models: []string{"test:first"}},
		{Prompt: "Unselected prompt", Models: []string{"test:second"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "variants launched", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && len(group.Runs) == 3 && group.Runs[2].Status == "launched"
	})
	for i, run := range group.Runs {
		if run.Variant != i+1 || run.Session == nil || run.SessionID == "" {
			t.Fatalf("run %d lost its variant or session: %+v", i, run)
		}
		if got := multiRunUserPrompt(bus, run.SessionID); got != group.Prompts[i] {
			t.Fatalf("run %d got %q, want %q", i, got, group.Prompts[i])
		}
	}
	if group.Runs[0].Model != group.Runs[1].Model || group.Runs[0].SessionID == group.Runs[1].SessionID {
		t.Fatalf("same model did not get distinct sessions: %+v", group.Runs)
	}
	for i, runtime := range []*fakeRuntime{first, second} {
		id := group.Runs[i].SessionID
		runtime.events <- domain.Event{Type: domain.EventTurnEnded, SessionID: id, Result: &domain.TurnResult{Text: "reply from " + string(id)}}
	}
	eventually(t, "both selected variants are ready", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Runs[0].Ready && group.Runs[1].Ready
	})
	fusion, err := runs.Fuse(ctx, group.ID, FusionInput{Model: "test:second", Sources: []domain.SessionID{group.Runs[1].SessionID, group.Runs[0].SessionID}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "fusion launched", func() bool {
		detail, err := runs.Detail(ctx, group.ID)
		if err == nil && detail.Fusions[0].Status == "launched" {
			fusion = detail.Fusions[0]
			return true
		}
		return false
	})
	prompt := multiRunUserPrompt(bus, fusion.SessionID)
	var manifest struct {
		Task  string
		Tasks []struct {
			Variant int
			Prompt  string
		}
		Sources []struct {
			Variant int
			Reply   string
		}
	}
	_, body, _ := strings.Cut(prompt, "\n\n")
	err = json.Unmarshal([]byte(body), &manifest)
	if err != nil || manifest.Task != "" || len(manifest.Tasks) != 2 || len(manifest.Sources) != 2 {
		t.Fatalf("wrong fusion manifest %s, %v", prompt, err)
	}
	for i, task := range manifest.Tasks {
		if task.Variant != i+1 || task.Prompt != group.Prompts[i] {
			t.Fatalf("task %d: %+v", i, task)
		}
	}
	for i, source := range manifest.Sources {
		if source.Variant != 2-i || source.Reply != "reply from "+string(group.Runs[1-i].SessionID) {
			t.Fatalf("source %d: %+v", i, source)
		}
	}
}

func multiRunUserPrompt(bus *fakeBus, id domain.SessionID) string {
	for _, event := range bus.snapshot() {
		if event.SessionID == id && event.Item != nil && event.Item.Kind == domain.ItemUserMessage {
			return event.Item.Text
		}
	}
	return ""
}

func TestMultiRunRejectsInvalidPromptVariants(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager}, nil, nil, nil, nil)
	first := MultiRunVariant{Prompt: "First", Models: []string{"test:first"}}
	for _, variants := range [][]MultiRunVariant{
		{{Prompt: " ", Models: []string{"test:first"}}, first},
		{{Prompt: "No model"}, first},
		{{Prompt: "Duplicate model", Models: []string{"test:first", "test:first"}}, first},
		{first},
		{first, first, first, first, first, first},
	} {
		if _, err := runs.Start(ctx, MultiRunInput{Name: "Compare", Cwd: "/repo", Variants: variants}); !errors.Is(err, ErrInvalidMultiRun) {
			t.Fatalf("accepted invalid variants %+v: %v", variants, err)
		}
	}
	if _, err := runs.Start(ctx, MultiRunInput{Name: "Compare", Cwd: "/repo", Prompt: "Ambiguous", Models: []string{"test:first"}, Variants: []MultiRunVariant{first, first}}); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("accepted ambiguous formats: %v", err)
	}
	if len(repo.groups) != 0 {
		t.Fatal("invalid run created a group")
	}
}

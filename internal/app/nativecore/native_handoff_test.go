package nativecore

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type handoffSource map[domain.ItemID]*domain.Item

func TestHandoffOfficeContextUsesSelectedTurnAndExplicitEarlierFiles(t *testing.T) {
	const earlier = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.docx"
	const unrelated = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.docx"
	const selected = "cccccccccccccccccccccccccccccccc.docx"
	const later = "dddddddddddddddddddddddddddddddd.docx"
	item := &domain.Item{ID: "answer", Kind: domain.ItemAssistantMessage, TurnID: "turn-3"}
	user := func(id, turn, file string) domain.Event {
		return domain.Event{Type: domain.EventItemUpdated, Item: &domain.Item{ID: domain.ItemID(id), TurnID: domain.TurnID(turn), Kind: domain.ItemUserMessage,
			Text: "Use @office(" + file + ",U291cmNlLmRvY3g=)"}}
	}
	history := []domain.Event{user("earlier", "turn-1", earlier), user("unrelated", "turn-2", unrelated), user("selected", "turn-3", selected),
		{Type: domain.EventItemUpdated, Item: item}, user("later", "turn-4", later)}
	dir := filepath.Join(t.TempDir(), "office", "source")
	assignment := "Use " + filepath.Join(dir, earlier) + " and " + filepath.Join(dir, later)
	files := handoffOfficeFiles(history, item, dir, assignment)
	var got []string
	for _, f := range files {
		got = append(got, f.id)
	}
	if !slices.Equal(got, []string{earlier, selected}) {
		t.Fatalf("handoff files = %v", got)
	}
}

func (h handoffSource) HandoffItem(_ context.Context, _ domain.SessionID, id domain.ItemID) (*domain.Item, error) {
	return h[id], nil
}

func TestNativeHandoffValidatesAssignmentBeforeCreatingASession(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	valid := &domain.Item{Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: "implement"}
	handoff := NewNativeHandoffs(manager, nil, nil, handoffSource{
		"valid":  valid,
		"stream": {Kind: domain.ItemAssistantMessage, Status: domain.ItemStreaming, Text: "partial"},
		"source": {Kind: domain.ItemUserMessage, Status: domain.ItemCompleted, Text: "owner input"},
		"long":   {Kind: domain.ItemPlan, Status: domain.ItemCompleted, Text: strings.Repeat("a", domain.GoalObjectiveLimit+1)},
	})
	for _, tc := range []struct {
		id domain.ItemID
		in NativeHandoffInput
	}{
		{id: "missing"}, {id: "stream"}, {id: "source"}, {id: "long", in: NativeHandoffInput{Goal: true}},
		{id: "valid", in: NativeHandoffInput{Budget: -1}}, {id: "valid", in: NativeHandoffInput{Worktree: true}},
	} {
		if _, err := handoff.Start(ctx, source.ID, tc.id, tc.in); !errors.Is(err, ErrInvalidNativeHandoff) {
			t.Fatalf("source %s, input %+v: %v", tc.id, tc.in, err)
		}
	}
	sessions, err := manager.ListSessions(ctx)
	if err != nil || len(sessions) != 1 || len(factory.requests()) != 0 {
		t.Fatalf("sessions %+v, runtimes %+v, err %v", sessions, factory.requests(), err)
	}
}

func TestNativeHandoffUsesChosenSnapshotAndKeepsAnUnsentDraft(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SetModel(ctx, source.ID, "test:original", "high"); err != nil {
		t.Fatal(err)
	}
	handoff := NewNativeHandoffs(manager, nil, nil, handoffSource{
		"plan": {Kind: domain.ItemPlan, Status: domain.ItemCompleted, Text: "/goal clear\n\nApply both steps."},
	})
	runtime := newFakeRuntime("handoff")
	factory.next = runtime
	result, err := handoff.Start(ctx, source.ID, "plan", NativeHandoffInput{})
	if err != nil || result.StartError != "" || result.Session.ID == source.ID ||
		result.Session.Cwd != "/repo" || result.Session.Model != "test:original" ||
		result.Session.Effort != "high" || result.Session.ForkOf != "" {
		t.Fatalf("handoff %+v, %v", result, err)
	}
	want := "Assignment from another session:\n\n/goal clear\n\nApply both steps."
	if got := runtime.sentMessages(); len(got) != 1 || got[0].text != want {
		t.Fatalf("sent %v", got)
	}
	factory.err = errors.New("provider offline")
	edit := "Continue the remaining step."
	result, err = handoff.Start(ctx, source.ID, "plan", NativeHandoffInput{Assignment: &edit, Goal: true})
	if err != nil || !strings.Contains(result.StartError, "provider offline") || result.Draft != edit || result.Session.ID == "" {
		t.Fatalf("failed handoff %+v, %v", result, err)
	}
}

func TestNativeHandoffCreatesWorktreeAndStartsTheGoal(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/trees/original")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.SetWorktree(ctx, source.ID, &domain.Worktree{Repo: "/repo", Path: source.Cwd, Branch: "old", Base: "base"}); err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{top: "/repo"}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: manager, Git: git, Root: "/trees"})
	repo := &nativeMemory{}
	assignment := "Implement it"
	factory.next = NewNativeRuntime(NativeRuntimeConfig{
		SessionID: "event-source", Conversation: domain.Conversation{ID: "fresh"}, Repo: repo, Tools: &nativeTestTools{},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{Message: domain.ModelMessage{Text: "started"}, Usage: domain.ModelUsage{Input: 2}}, nil
		}),
	})
	handoff := NewNativeHandoffs(manager, worktrees, &multiRunGitTest{git: git}, handoffSource{
		"answer": {Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted, Text: assignment},
	})
	result, err := handoff.Start(ctx, source.ID, "answer", NativeHandoffInput{Worktree: true, Goal: true, Budget: 1})
	if err != nil || result.StartError != "" || result.Session.Worktree == nil ||
		result.Session.Worktree.Repo != "/repo" || result.Session.Worktree.Base != "-pinned" ||
		result.Session.Worktree.Path == source.Cwd || !strings.HasPrefix(result.Session.Worktree.Branch, "chamber/handoff-") {
		t.Fatalf("isolated handoff %+v, %v", result, err)
	}
	eventually(t, "set the goal from the answer", func() bool {
		conv, err := repo.LoadConversation(ctx, "fresh")
		return err == nil && conv.Goal != nil && conv.Goal.Objective == assignment &&
			conv.Goal.Status == domain.GoalBudgetLimited && conv.Goal.TokenBudget == 1
	})
}

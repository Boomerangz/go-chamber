package nativecore

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeGoalReaderFunc func(context.Context, string) (*domain.Goal, error)

func (f nativeGoalReaderFunc) LoadGoal(ctx context.Context, id string) (*domain.Goal, error) {
	return f(ctx, id)
}

func (f nativeGoalReaderFunc) LoadTodos(context.Context, string) ([]domain.TodoItem, error) {
	return nil, nil
}

func TestChangeNativeGoalValidatesTheObjectiveApartFromItsLocalSnapshot(t *testing.T) {
	ctx := t.Context()
	manager, _, _, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	data := strings.Repeat("local text\n", 2000)
	seen := make(chan string, 1)
	factory.next = NewNativeRuntime(NativeRuntimeConfig{
		SessionID: source.ID, Conversation: domain.Conversation{ID: "journal"}, Repo: &nativeMemory{}, Tools: &nativeTestTools{},
		Model: nativeModelFunc(func(_ context.Context, request domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
			seen <- request.Messages[0].Text
			return domain.ModelResult{Message: domain.ModelMessage{Text: "result"}, Usage: domain.ModelUsage{Input: 40}}, nil
		}),
	})
	marker := "@text(" + strings.Repeat("a", 32) + ",cGxhbi50eHQ=." + base64.StdEncoding.EncodeToString([]byte(data)) + ")"
	if err := manager.ChangeNativeGoal(ctx, source.ID, app.GoalCommand{Kind: "set", Objective: "Follow " + marker, Budget: 2}, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "goal preserves its readable objective and the budget", func() bool {
		current, err := manager.GetSession(ctx, source.ID)
		return err == nil && current.Goal != nil && current.Goal.Objective == "Follow [File: plan.txt]" && current.Goal.Status == domain.GoalBudgetLimited
	})
	select {
	case input := <-seen:
		if !strings.Contains(input, `"path":"plan.txt","text":"local text\n`) || strings.Contains(input, marker) {
			t.Fatal("the model did not receive the readable local file snapshot")
		}
	default:
		t.Fatal("goal turn did not reach the model")
	}
}

func TestRestoreNativeGoalPausesAnInterruptedPursuit(t *testing.T) {
	ctx := context.Background()
	repo := newMemRepo()
	bus := newFakeBus()
	goal := domain.Goal{Objective: "verify", Status: domain.GoalActive, TokensUsed: 81, TokenBudget: 140}
	manager := app.NewManager(app.ManagerConfig{
		Repo: repo, Eraser: repo, Bus: bus, History: bus,
		NativeGoals: nativeGoalReaderFunc(func(_ context.Context, id string) (*domain.Goal, error) {
			if id != "journal" {
				return nil, errors.New("unknown journal")
			}
			return &goal, nil
		}),
	})
	t.Cleanup(manager.Close)
	if err := repo.Save(ctx, domain.SessionSnapshot{ID: "session", NativeID: "journal", Agent: domain.AgentNative, Cwd: "/repo", Status: domain.StatusRunning}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	snap, err := manager.GetSession(ctx, "session")
	if err != nil || snap.Goal == nil || snap.Goal.Status != domain.GoalPaused || snap.Goal.TokensUsed != 81 ||
		snap.Goal.TokenBudget != 140 || snap.Goal.Note != "interrupted by a restart" {
		t.Fatalf("restored session %+v, %v", snap, err)
	}
}

func TestChangeNativeGoalPreservesBudgetAccountingAndRejectsReplacement(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	factory.next = NewNativeRuntime(NativeRuntimeConfig{
		SessionID: source.ID, Conversation: domain.Conversation{ID: "journal"},
		Repo: &nativeMemory{}, Tools: &nativeTestTools{},
		Model: nativeModelFunc(func(context.Context, domain.ModelRequest, func(domain.ModelDelta) error) (domain.ModelResult, error) {
			return domain.ModelResult{Message: domain.ModelMessage{Text: "result"}, Usage: domain.ModelUsage{Input: 9}}, nil
		}),
	})
	for _, command := range []app.GoalCommand{
		{Kind: "pause"}, {Kind: "resume"}, {Kind: "set", Objective: " "}, {Kind: "set", Objective: "ok", Budget: -1},
	} {
		if err := manager.ChangeNativeGoal(ctx, source.ID, command, nil); !errors.Is(err, app.ErrInvalidNativeGoal) {
			t.Fatalf("invalid command %+v returned %v", command, err)
		}
	}
	command := app.GoalCommand{Kind: "set", Objective: " clear ", Budget: 2}
	if err := manager.ChangeNativeGoal(ctx, source.ID, command, nil); err != nil {
		t.Fatal(err)
	}
	waitGoal := func(label string, test func(*domain.Goal) bool) {
		t.Helper()
		eventually(t, label, func() bool {
			snap, err := manager.GetSession(ctx, source.ID)
			return err == nil && snap.Status == domain.StatusIdle && test(snap.Goal)
		})
	}
	waitGoal("budget reached", func(goal *domain.Goal) bool {
		return goal != nil && goal.Objective == "clear" && goal.Status == domain.GoalBudgetLimited && goal.TokensUsed == 9
	})
	for _, rejected := range []app.GoalCommand{command, {Kind: "resume"}} {
		if err := manager.ChangeNativeGoal(ctx, source.ID, rejected, nil); !errors.Is(err, app.ErrInvalidNativeGoal) {
			t.Fatalf("rejected command %+v returned %v", rejected, err)
		}
	}
	edit := app.GoalCommand{Kind: "edit", Objective: "verify", Budget: 20}
	if err := manager.ChangeNativeGoal(ctx, source.ID, edit, nil); err != nil {
		t.Fatal(err)
	}
	waitGoal("updated objective and budget", func(goal *domain.Goal) bool {
		return goal != nil && goal.Objective == "verify" && goal.TokensUsed == 9 && goal.TokenBudget == 20
	})
	if err := manager.ChangeNativeGoal(ctx, source.ID, app.GoalCommand{Kind: "clear"}, nil); err != nil {
		t.Fatal(err)
	}
	waitGoal("removed goal", func(goal *domain.Goal) bool { return goal == nil })
}

package nativecore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestGoalToolsLifecycleAndAuthority(t *testing.T) {
	tools := &hookTestTools{}
	createArgs, _ := json.Marshal(map[string]any{"objective": "Ship feature X", "tokenBudget": 5000})
	editArgs, _ := json.Marshal(map[string]any{"action": "edit", "tokenBudget": 8000})
	pauseArgs, _ := json.Marshal(map[string]any{"action": "pause", "reason": "waiting for input"})

	model := &scriptedModel{
		steps: []domain.ModelMessage{
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "g0", Name: "get_goal", Arguments: []byte(`{}`)}}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "g1", Name: "create_goal", Arguments: createArgs}}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "g2", Name: "update_goal", Arguments: editArgs}}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "g3", Name: "update_goal", Arguments: pauseArgs}}},
			{Role: "assistant", Text: "goal paused"},
		},
	}

	r, repo := hookRuntime(t, model, tools, nil, extensions.ToolPolicy{}, nil)
	if err := r.Send(context.Background(), "t1", "manage goal"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)

	// get_goal saw null first.
	var sawNull bool
	for _, m := range model.requests[1].Messages {
		if m.Role == "tool" && strings.Contains(m.Text, `"goal":null`) {
			sawNull = true
		}
	}
	if !sawNull {
		t.Fatal("expected get_goal to return null initially")
	}

	// Goal persisted with updated budget and paused status.
	conv := savedConversation(t, repo)
	if conv.Goal == nil || conv.Goal.Objective != "Ship feature X" || conv.Goal.TokenBudget != 8000 || conv.Goal.Status != domain.GoalPaused {
		t.Fatalf("unexpected persisted goal: %+v", conv.Goal)
	}

	var goalEvents int
	for _, ev := range events {
		if ev.Type == domain.EventGoal {
			goalEvents++
		}
	}
	if goalEvents < 3 {
		t.Fatalf("expected >=3 EventGoal emissions, got %d", goalEvents)
	}
	endResult := events[len(events)-1].Result
	if endResult == nil || endResult.Goal == nil || endResult.Goal.Status != domain.GoalPaused {
		t.Fatalf("expected TurnResult.Goal to reflect paused goal, got %+v", endResult)
	}
}

func TestGoalToolsRejectScheduledAndSubagentAuthority(t *testing.T) {
	tools := &hookTestTools{}
	createArgs, _ := json.Marshal(map[string]any{"objective": "Unauthorized"})
	model := &scriptedModel{
		steps: []domain.ModelMessage{
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "g1", Name: "create_goal", Arguments: createArgs}}},
			{Role: "assistant", Text: "blocked"},
		},
	}

	// Scheduled context is not direct-human.
	r, _ := hookRuntime(t, model, tools, nil, extensions.ToolPolicy{}, nil)
	ctx := app.WithOrigin(context.Background(), domain.OriginScheduled)
	if err := r.Send(ctx, "t1", "scheduled run"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	var toolMsg string
	for _, m := range model.requests[1].Messages {
		if m.Role == "tool" {
			toolMsg = m.Text
		}
	}
	if !strings.Contains(toolMsg, "direct human turn") {
		t.Fatalf("expected direct human authority error, got %q", toolMsg)
	}

	// Subagent hides goal tools and rejects direct call.
	subRepo := &nativeMemory{}
	sub := NewNativeRuntime(NativeRuntimeConfig{
		SessionID: "sub", Conversation: domain.Conversation{ID: "sub", Parent: "parent", Depth: 1, Model: "test"},
		Model: &scriptedModel{}, Tools: tools, Repo: subRepo, PermissionMode: "full-access",
	})
	defer func() { _ = sub.Close() }()
	for _, def := range sub.definitions() {
		if def.Name == "get_goal" || def.Name == "create_goal" || def.Name == "update_goal" {
			t.Fatalf("subagent should not see goal tool %q", def.Name)
		}
	}
}

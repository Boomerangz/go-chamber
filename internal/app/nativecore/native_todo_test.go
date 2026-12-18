package nativecore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/extensions"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestTodoWriteValidationPersistAndEvents(t *testing.T) {
	tools := &hookTestTools{}
	args, _ := json.Marshal(map[string]any{
		"todos": []map[string]string{
			{"content": "Inspect code", "status": "completed"},
			{"content": "Write tests", "status": "in_progress"},
			{"content": "Commit", "status": "pending"},
		},
	})
	clearArgs := []byte(`{"todos":[]}`)
	model := &scriptedModel{
		steps: []domain.ModelMessage{
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "c1", Name: "todo_write", Arguments: args}}},
			{Role: "assistant", Text: "updated"},
		},
	}

	r, repo := hookRuntime(t, model, tools, nil, extensions.ToolPolicy{}, nil)
	if err := r.Send(context.Background(), "t1", "track tasks"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)

	var todoEvents int
	for _, ev := range events {
		if ev.Type == domain.EventTodo {
			todoEvents++
			if len(ev.Todos) != 3 || ev.Todos[1].Status != domain.TodoInProgress {
				t.Fatalf("unexpected todo event: %+v", ev.Todos)
			}
		}
	}
	if todoEvents != 1 {
		t.Fatalf("expected 1 EventTodo, got %d", todoEvents)
	}
	conv := savedConversation(t, repo)
	if len(conv.Todos) != 3 || conv.Todos[0].Content != "Inspect code" {
		t.Fatalf("persisted todos = %+v", conv.Todos)
	}

	// Second turn clears todos.
	model.steps = append(model.steps,
		domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "c2", Name: "todo_write", Arguments: clearArgs}}},
		domain.ModelMessage{Role: "assistant", Text: "cleared"},
	)
	if err := r.Send(context.Background(), "t2", "clear"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)
	conv = savedConversation(t, repo)
	if len(conv.Todos) != 0 {
		t.Fatalf("expected cleared todos, got %+v", conv.Todos)
	}
}

func TestTodoWriteReminderAfter20AssistantSteps(t *testing.T) {
	tools := &hookTestTools{}
	r, _ := hookRuntime(t, &scriptedModel{}, tools, nil, extensions.ToolPolicy{}, nil)
	r.cfg.Conversation.Todos = []domain.TodoItem{
		{Content: "Done", Status: domain.TodoCompleted},
		{Content: "Open item", Status: domain.TodoInProgress},
	}
	for range 19 {
		r.cfg.Conversation.Messages = append(r.cfg.Conversation.Messages, domain.ModelMessage{Role: "assistant", Text: "step"})
	}
	if rem := r.todoReminder(); rem != "" {
		t.Fatalf("should not remind at 19 steps, got %q", rem)
	}
	r.cfg.Conversation.Messages = append(r.cfg.Conversation.Messages, domain.ModelMessage{Role: "assistant", Text: "step 20"})
	rem := r.todoReminder()
	if !strings.Contains(rem, "<system-reminder>") || !strings.Contains(rem, "Open item") {
		t.Fatalf("expected reminder at 20 steps, got %q", rem)
	}
}

package nativecore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	todoReminderSteps    = 20
	todoReminderMaxBytes = 8 << 10
	todoReminderPrefix   = "<system-reminder> An open task list has remained unchanged"
)

var todoTool = domain.ModelTool{
	Name:        "todo_write",
	Description: "Replace the session-level todo checklist. Use for multi-step work across turns; keep at most one item in_progress, or pass an empty array to clear.",
	Parameters: json.RawMessage(`{
		"type":"object",
		"properties":{
			"todos":{
				"type":"array",
				"items":{
					"type":"object",
					"properties":{
						"content":{"type":"string"},
						"status":{"type":"string","enum":["pending","in_progress","completed"]}
					},
					"required":["content","status"],
					"additionalProperties":false
				}
			}
		},
		"required":["todos"],
		"additionalProperties":false
	}`),
}

// ReportTodos emits the current session todo list as a live EventTodo projection.
func (r *NativeRuntime) ReportTodos() {
	r.Emit(domain.Event{
		Type:  domain.EventTodo,
		Todos: append([]domain.TodoItem(nil), r.cfg.Conversation.Todos...),
	})
}

func (r *NativeRuntime) updateTodos(_ context.Context, call domain.ModelToolCall) (string, error) {
	var args struct {
		Todos []domain.TodoItem `json:"todos"`
	}
	dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return "", fmt.Errorf("invalid tool arguments: %w", err)
	}
	if args.Todos == nil {
		return "", fmt.Errorf("invalid tool arguments: todos array is required")
	}
	for i := range args.Todos {
		args.Todos[i].Content = strings.TrimSpace(args.Todos[i].Content)
	}
	if err := domain.ValidateTodos(args.Todos); err != nil {
		return "", err
	}
	if len(args.Todos) == 0 {
		r.cfg.Conversation.Todos = nil
	} else {
		r.cfg.Conversation.Todos = append([]domain.TodoItem(nil), args.Todos...)
	}
	if err := r.persist(); err != nil {
		return "", err
	}
	r.ReportTodos()
	if len(args.Todos) == 0 {
		return "Todo list cleared.", nil
	}
	var pending, inProgress, completed int
	for _, item := range args.Todos {
		switch item.Status {
		case domain.TodoPending:
			pending++
		case domain.TodoInProgress:
			inProgress++
		case domain.TodoCompleted:
			completed++
		}
	}
	return fmt.Sprintf("Updated todo list: %d pending, %d in progress, %d completed.", pending, inProgress, completed), nil
}

func hasOpenTodos(todos []domain.TodoItem) bool {
	for _, item := range todos {
		if item.Status != domain.TodoCompleted {
			return true
		}
	}
	return false
}

func (r *NativeRuntime) todoReminder() string {
	if !r.cfg.ToolPolicy.Allows(todoTool.Name) || !hasOpenTodos(r.cfg.Conversation.Todos) {
		return ""
	}
	stepsSince := 0
	for i := len(r.cfg.Conversation.Messages) - 1; i >= 0; i-- {
		m := r.cfg.Conversation.Messages[i]
		if m.Role == "user" && strings.HasPrefix(m.Text, todoReminderPrefix) {
			break
		}
		if m.Role == "assistant" {
			usedTodo := false
			for _, tc := range m.ToolCalls {
				if tc.Name == todoTool.Name {
					usedTodo = true
					break
				}
			}
			if usedTodo {
				break
			}
			stepsSince++
		}
	}
	if stepsSince < todoReminderSteps {
		return ""
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "%s for %d steps. Reconcile it with actual progress or invoke todo_write with the entire replacement array. If tracking adds no value, clear the list with todos: [].\n\nCurrent todo list:\n", todoReminderPrefix, stepsSince)
	writeCurrentTodos(&sb, r.cfg.Conversation.Todos)
	sb.WriteString("</system-reminder>")
	return sb.String()
}

func writeCurrentTodos(sb *strings.Builder, todos []domain.TodoItem) {
	firstOpen := 0
	for i, item := range todos {
		if item.Status != domain.TodoCompleted {
			firstOpen = i
			break
		}
	}
	startIdx := max(0, firstOpen-3)
	if startIdx > 0 {
		fmt.Fprintf(sb, "... (%d completed items omitted)\n", startIdx)
	}
	for _, item := range todos[startIdx:] {
		mark := "[ ]"
		switch item.Status {
		case domain.TodoCompleted:
			mark = "[x]"
		case domain.TodoInProgress:
			mark = "[-]"
		}
		line := fmt.Sprintf("- %s %s\n", mark, item.Content)
		if sb.Len()+len(line)+len("</system-reminder>") > todoReminderMaxBytes {
			sb.WriteString("...\n")
			break
		}
		sb.WriteString(line)
	}
}

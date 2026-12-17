package domain

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoCompleted  TodoStatus = "completed"
)

type TodoItem struct {
	Content string     `json:"content"`
	Status  TodoStatus `json:"status"`
}

const (
	MaxTodoItems        = 50
	MaxTodoContentRunes = 500
	MaxTodoContentBytes = 2000
)

func ValidateTodos(items []TodoItem) error {
	if len(items) > MaxTodoItems {
		return fmt.Errorf("todo list exceeds %d items", MaxTodoItems)
	}
	seen := make(map[string]bool, len(items))
	inProgress := 0
	for i, item := range items {
		content := strings.TrimSpace(item.Content)
		if content == "" {
			return fmt.Errorf("todo item %d has empty content", i+1)
		}
		if len(content) > MaxTodoContentBytes || utf8.RuneCountInString(content) > MaxTodoContentRunes || !utf8.ValidString(content) {
			return fmt.Errorf("todo item %d exceeds content limit", i+1)
		}
		if seen[content] {
			return fmt.Errorf("duplicate todo item %q", content)
		}
		seen[content] = true
		switch item.Status {
		case TodoPending, TodoCompleted:
		case TodoInProgress:
			inProgress++
			if inProgress > 1 {
				return errors.New("at most one todo item can be in_progress")
			}
		default:
			return fmt.Errorf("invalid todo status %q", item.Status)
		}
	}
	return nil
}

package domain

import (
	"strings"
	"testing"
)

func TestValidateTodos(t *testing.T) {
	if err := ValidateTodos(nil); err != nil {
		t.Fatalf("empty todo list should be valid: %v", err)
	}
	valid := []TodoItem{
		{Content: "First task", Status: TodoCompleted},
		{Content: "Second task", Status: TodoInProgress},
		{Content: "Third task", Status: TodoPending},
	}
	if err := ValidateTodos(valid); err != nil {
		t.Fatalf("valid todos rejected: %v", err)
	}

	// Duplicate content.
	if err := ValidateTodos([]TodoItem{
		{Content: "dup", Status: TodoPending},
		{Content: "dup", Status: TodoCompleted},
	}); err == nil {
		t.Fatal("expected duplicate content error")
	}

	// More than one in_progress.
	if err := ValidateTodos([]TodoItem{
		{Content: "a", Status: TodoInProgress},
		{Content: "b", Status: TodoInProgress},
	}); err == nil {
		t.Fatal("expected multiple in_progress error")
	}

	// Empty content.
	if err := ValidateTodos([]TodoItem{{Content: "   ", Status: TodoPending}}); err == nil {
		t.Fatal("expected empty content error")
	}

	// Invalid status.
	if err := ValidateTodos([]TodoItem{{Content: "a", Status: "done"}}); err == nil {
		t.Fatal("expected invalid status error")
	}

	// Too many items (> 50).
	many := make([]TodoItem, 51)
	for i := range many {
		many[i] = TodoItem{Content: strings.Repeat("x", i%10+1) + string(rune('a'+i/26)) + string(rune('a'+i%26)), Status: TodoPending}
	}
	if err := ValidateTodos(many); err == nil {
		t.Fatal("expected max items error")
	}

	// Content too long (> 500 runes).
	if err := ValidateTodos([]TodoItem{{Content: strings.Repeat("a", 501), Status: TodoPending}}); err == nil {
		t.Fatal("expected content length error")
	}
}

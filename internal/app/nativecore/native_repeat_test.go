package nativecore

import (
	"context"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/extensions"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestRepeatGuardCanonicalizationThresholdsAndExclusions(t *testing.T) {
	var g repeatGuard

	// Equivalent JSON with different key ordering & whitespace matches.
	c1 := domain.ModelToolCall{Name: "read", Arguments: []byte(`{"b": 2, "a": 1}`)}
	c2 := domain.ModelToolCall{Name: "read", Arguments: []byte(`{ "a":1,"b":2 }`)}

	if r := g.Observe(c1, nil); r != "" {
		t.Fatalf("1st call should not remind: %q", r)
	}
	if r := g.Observe(c2, nil); r != "" {
		t.Fatalf("2nd call should not remind: %q", r)
	}
	// Excluded tool is transparent: does not reset or increment.
	if r := g.Observe(domain.ModelToolCall{Name: "update_plan", Arguments: []byte(`{}`)}, nil); r != "" {
		t.Fatalf("excluded tool should not remind: %q", r)
	}
	// 3rd repeat -> short reminder.
	r3 := g.Observe(c1, nil)
	if !strings.Contains(r3, "<system-reminder>") || !strings.Contains(r3, "repeating the exact same tool call") {
		t.Fatalf("expected short reminder at 3, got %q", r3)
	}
	// 4th -> silent.
	if r := g.Observe(c1, nil); r != "" {
		t.Fatalf("4th call should be silent, got %q", r)
	}
	// 5th -> detailed reminder with tool name & args preview.
	r5 := g.Observe(c1, nil)
	if !strings.Contains(r5, "read") || !strings.Contains(r5, "5 times") {
		t.Fatalf("expected detailed reminder at 5, got %q", r5)
	}

	// Successful restartAfter resets streak.
	if r := g.Observe(domain.ModelToolCall{Name: "job_output", Arguments: []byte(`{"id":"j1"}`)}, nil); r != "" {
		t.Fatalf("restartAfter should not remind: %q", r)
	}
	for range 3 {
		if r := g.Observe(domain.ModelToolCall{Name: "job_wait", Arguments: []byte(`{"ids":["j1","j2"]}`)}, nil); r != "" {
			t.Fatalf("batch wait should not remind: %q", r)
		}
	}
	if r := g.Observe(c1, nil); r != "" {
		t.Fatalf("after reset, 1st call should not remind: %q", r)
	}

	// Different numbers (1 vs 1.0) are distinct.
	g.Reset()
	_ = g.Observe(domain.ModelToolCall{Name: "read", Arguments: []byte(`{"n":1}`)}, nil)
	_ = g.Observe(domain.ModelToolCall{Name: "read", Arguments: []byte(`{"n":1}`)}, nil)
	if r := g.Observe(domain.ModelToolCall{Name: "read", Arguments: []byte(`{"n":1.0}`)}, nil); r != "" {
		t.Fatalf("1 and 1.0 should not match: %q", r)
	}
}

func TestNativeRuntimeRepeatReminderIntegration(t *testing.T) {
	tools := &hookTestTools{
		tools: []domain.ModelTool{{Name: "read"}},
		exec: func(context.Context, domain.ModelToolCall) (string, error) {
			return "same output", nil
		},
	}
	call := domain.ModelToolCall{ID: "c", Name: "read", Arguments: []byte(`{"path":"a.txt"}`)}
	model := &scriptedModel{
		steps: []domain.ModelMessage{
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{call}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{call}},
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{call}},
			{Role: "assistant", Text: "switched approach"},
		},
	}

	r, _ := hookRuntime(t, model, tools, nil, extensions.ToolPolicy{}, nil)
	if err := r.Send(context.Background(), "t1", "loop"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)

	if len(model.requests) != 4 {
		t.Fatalf("expected 4 model requests, got %d", len(model.requests))
	}
	msgs := model.requests[3].Messages
	last := msgs[len(msgs)-1]
	if last.Role != "user" || !strings.Contains(last.Text, "<system-reminder>") {
		t.Fatalf("expected system-reminder user message before 4th infer, got %+v", last)
	}
}

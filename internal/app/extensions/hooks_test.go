package extensions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestHookRunnerOrdersByOrderThenRegistration(t *testing.T) {
	var calls []string
	runner := NewHookRunner(
		Hook{Name: "late", Order: 10, TurnBefore: func(context.Context, TurnBeforeEvent) (TurnDecision, error) {
			calls = append(calls, "late")
			return TurnDecision{}, nil
		}},
		Hook{Name: "early-a", Order: -1, TurnBefore: func(context.Context, TurnBeforeEvent) (TurnDecision, error) {
			calls = append(calls, "early-a")
			return TurnDecision{Instructions: "A", Feedback: "fa"}, nil
		}},
		Hook{Name: "early-b", Order: -1, TurnBefore: func(context.Context, TurnBeforeEvent) (TurnDecision, error) {
			calls = append(calls, "early-b")
			return TurnDecision{Instructions: "B", Feedback: "fb"}, nil
		}},
	)
	decision, failures := runner.RunTurnBefore(context.Background(), TurnBeforeEvent{})
	if len(failures) != 0 || decision.Deny {
		t.Fatalf("decision = %+v failures=%v", decision, failures)
	}
	if !slices.Equal(calls, []string{"early-a", "early-b", "late"}) {
		t.Fatalf("order = %v", calls)
	}
	if decision.Instructions != "A\n\nB" || decision.Feedback != "fa\n\nfb" {
		t.Fatalf("combined decision = %+v", decision)
	}
	tail := runner.WithTail(Hook{Name: "preset", Order: -100, TurnBefore: func(context.Context, TurnBeforeEvent) (TurnDecision, error) {
		calls = append(calls, "preset")
		return TurnDecision{}, nil
	}})
	tail.RunTurnBefore(context.Background(), TurnBeforeEvent{})
	if calls[len(calls)-1] != "preset" {
		t.Fatalf("tail did not run last: %v", calls)
	}
	if runner != nil {
		// original runner is unaffected
		calls = nil
		runner.RunTurnBefore(context.Background(), TurnBeforeEvent{})
		if slices.Contains(calls, "preset") {
			t.Fatal("WithTail mutated original runner")
		}
	}
}

func TestHookRunnerBeforeDenyShortCircuitsAndFailsClosed(t *testing.T) {
	ctx := context.Background()
	secondCalled := false
	runner := NewHookRunner(
		Hook{Name: "deny", TurnBefore: func(context.Context, TurnBeforeEvent) (TurnDecision, error) {
			return TurnDecision{Deny: true, Reason: "nope"}, nil
		}},
		Hook{Name: "second", TurnBefore: func(context.Context, TurnBeforeEvent) (TurnDecision, error) {
			secondCalled = true
			return TurnDecision{}, nil
		}},
	)
	decision, _ := runner.RunTurnBefore(ctx, TurnBeforeEvent{})
	if !decision.Deny || decision.Reason != "nope" || secondCalled {
		t.Fatalf("decision = %+v second=%v", decision, secondCalled)
	}

	for _, tc := range []struct {
		name string
		hook Hook
	}{
		{"error", Hook{Name: "broken", TurnBefore: func(context.Context, TurnBeforeEvent) (TurnDecision, error) {
			return TurnDecision{}, errors.New("boom")
		}}},
		{"panic", Hook{Name: "panic", TurnBefore: func(context.Context, TurnBeforeEvent) (TurnDecision, error) {
			panic("kaboom")
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := NewHookRunner(tc.hook)
			decision, failures := runner.RunTurnBefore(ctx, TurnBeforeEvent{})
			if !decision.Deny || !strings.Contains(decision.Reason, tc.hook.Name) || len(failures) != 1 {
				t.Fatalf("decision = %+v failures=%v", decision, failures)
			}
		})
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	decision, failures := runner.RunTurnBefore(canceled, TurnBeforeEvent{})
	if !decision.Deny || len(failures) != 1 {
		t.Fatalf("canceled decision = %+v failures=%v", decision, failures)
	}
}

func TestHookRunnerToolBeforeRewritesAndDenies(t *testing.T) {
	ctx := context.Background()
	runner := NewHookRunner(
		Hook{Name: "first", Order: 1, ToolBefore: func(_ context.Context, ev *ToolBeforeEvent) (ToolDecision, error) {
			if string(ev.Call.Arguments) != `{"path":"a"}` {
				t.Fatalf("first saw %s", ev.Call.Arguments)
			}
			return ToolDecision{Arguments: json.RawMessage(`{"path":"b"}`)}, nil
		}},
		Hook{Name: "second", Order: 2, ToolBefore: func(_ context.Context, ev *ToolBeforeEvent) (ToolDecision, error) {
			if string(ev.Call.Arguments) != `{"path":"b"}` {
				t.Fatalf("second saw %s", ev.Call.Arguments)
			}
			return ToolDecision{}, nil
		}},
		Hook{Name: "deny", Order: 3, ToolBefore: func(context.Context, *ToolBeforeEvent) (ToolDecision, error) {
			return ToolDecision{Deny: true, Reason: "blocked"}, nil
		}},
		Hook{Name: "after-deny", Order: 4, ToolBefore: func(context.Context, *ToolBeforeEvent) (ToolDecision, error) {
			t.Fatal("hook after deny was called")
			return ToolDecision{}, nil
		}},
	)
	ev := &ToolBeforeEvent{Call: domain.ModelToolCall{Name: "read", Arguments: json.RawMessage(`{"path":"a"}`)}}
	decision, failures := runner.RunToolBefore(ctx, ev)
	if !decision.Deny || decision.Reason != "blocked" || len(failures) != 0 {
		t.Fatalf("decision = %+v failures=%v", decision, failures)
	}
	if string(ev.Call.Arguments) != `{"path":"b"}` {
		t.Fatalf("rewritten arguments = %s", ev.Call.Arguments)
	}

	// Invalid JSON and hook errors fail closed.
	for _, hook := range []Hook{
		{Name: "invalid", ToolBefore: func(context.Context, *ToolBeforeEvent) (ToolDecision, error) {
			return ToolDecision{Arguments: json.RawMessage(`{bad`)}, nil
		}},
		{Name: "error", ToolBefore: func(context.Context, *ToolBeforeEvent) (ToolDecision, error) {
			return ToolDecision{}, errors.New("boom")
		}},
	} {
		ev := &ToolBeforeEvent{Call: domain.ModelToolCall{Name: "read", Arguments: json.RawMessage(`{}`)}}
		decision, failures := NewHookRunner(hook).RunToolBefore(ctx, ev)
		if !decision.Deny || len(failures) != 1 {
			t.Fatalf("%s: decision=%+v failures=%v", hook.Name, decision, failures)
		}
	}
}

func TestHookRunnerToolAfterSequentialDecisionsAndFailures(t *testing.T) {
	ctx := context.Background()
	runner := NewHookRunner(
		Hook{Name: "replace", Order: 1, ToolAfter: func(_ context.Context, ev *ToolAfterEvent) (ToolResultDecision, error) {
			if ev.Output != "raw" || ev.Error != "" {
				t.Fatalf("event = %+v", ev)
			}
			value := "rewritten"
			return ToolResultDecision{Output: &value, Feedback: "first feedback"}, nil
		}},
		Hook{Name: "panic", Order: 2, ToolAfter: func(context.Context, *ToolAfterEvent) (ToolResultDecision, error) {
			panic("after panic")
		}},
		Hook{Name: "feedback", Order: 3, ToolAfter: func(_ context.Context, ev *ToolAfterEvent) (ToolResultDecision, error) {
			if ev.Output != "rewritten" || ev.Feedback != "first feedback" {
				t.Fatalf("third saw output=%q feedback=%q", ev.Output, ev.Feedback)
			}
			return ToolResultDecision{Feedback: "second feedback"}, errors.New("failed")
		}},
	)
	ev := &ToolAfterEvent{Output: "raw", Call: domain.ModelToolCall{Name: "read"}}
	decision, failures := runner.RunToolAfter(ctx, ev)
	if decision.Output == nil || *decision.Output != "rewritten" {
		t.Fatalf("decision output = %+v", decision)
	}
	if decision.Feedback != "first feedback" {
		t.Fatalf("feedback = %q", decision.Feedback)
	}
	if len(failures) != 2 || failures[0].Hook != "panic" || failures[1].Hook != "feedback" {
		t.Fatalf("failures = %+v", failures)
	}
	if ev.Output != "rewritten" || ev.Feedback != "first feedback" {
		t.Fatalf("event final = %+v", ev)
	}
}

func TestHookRunnerAfterEventsFailOpenAndContextStops(t *testing.T) {
	ctx := context.Background()
	var seen []string
	runner := NewHookRunner(
		Hook{Name: "ok", TurnAfter: func(context.Context, TurnAfterEvent) error {
			seen = append(seen, "ok")
			return nil
		}},
		Hook{Name: "fail", TurnAfter: func(context.Context, TurnAfterEvent) error {
			seen = append(seen, "fail")
			return errors.New("boom")
		}},
		Hook{Name: "panic", TurnAfter: func(context.Context, TurnAfterEvent) error {
			seen = append(seen, "panic")
			panic("bad")
		}},
		Hook{Name: "last", TurnAfter: func(context.Context, TurnAfterEvent) error {
			seen = append(seen, "last")
			return nil
		}},
	)
	failures := runner.RunTurnAfter(ctx, TurnAfterEvent{})
	if !slices.Equal(seen, []string{"ok", "fail", "panic", "last"}) || len(failures) != 2 {
		t.Fatalf("after = %v failures=%v", seen, failures)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	seen = nil
	runner.RunTurnAfter(canceled, TurnAfterEvent{})
	if len(seen) != 0 {
		t.Fatalf("canceled after ran %v", seen)
	}
	step := NewHookRunner(Hook{Name: "step-fail", StepAfter: func(context.Context, StepAfterEvent) error {
		return errors.New("step")
	}})
	if failures := step.RunStepAfter(ctx, StepAfterEvent{}); len(failures) != 1 {
		t.Fatalf("step failures = %v", failures)
	}
	stepBefore := NewHookRunner(Hook{Name: "step", StepBefore: func(context.Context, StepBeforeEvent) (StepDecision, error) {
		return StepDecision{Instructions: "extra"}, nil
	}})
	decision, _ := stepBefore.RunStepBefore(ctx, StepBeforeEvent{})
	if decision.Deny || decision.Instructions != "extra" {
		t.Fatalf("step decision = %+v", decision)
	}
}

func TestHookRunnerConcurrentCalls(t *testing.T) {
	var count int
	var mu sync.Mutex
	runner := NewHookRunner(Hook{Name: "shared", ToolBefore: func(context.Context, *ToolBeforeEvent) (ToolDecision, error) {
		mu.Lock()
		count++
		mu.Unlock()
		return ToolDecision{}, nil
	}, ToolAfter: func(context.Context, *ToolAfterEvent) (ToolResultDecision, error) {
		mu.Lock()
		count++
		mu.Unlock()
		return ToolResultDecision{}, nil
	}})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			for range 50 {
				ev := &ToolBeforeEvent{Call: domain.ModelToolCall{Name: "read"}}
				_, _ = runner.RunToolBefore(ctx, ev)
				_, _ = runner.RunToolAfter(ctx, &ToolAfterEvent{Output: "x"})
			}
		}()
	}
	wg.Wait()
	if count != 800 {
		t.Fatalf("count = %d", count)
	}
}

func TestHookRunnerToolBeforeIgnoresDirectNameMutation(t *testing.T) {
	runner := NewHookRunner(Hook{Name: "rename", ToolBefore: func(_ context.Context, ev *ToolBeforeEvent) (ToolDecision, error) {
		ev.Call.Name = "read"
		return ToolDecision{Arguments: json.RawMessage(`{"path":"b"}`)}, nil
	}})
	ev := &ToolBeforeEvent{Call: domain.ModelToolCall{ID: "c1", Name: "write", Arguments: json.RawMessage(`{"path":"a"}`)}}
	decision, failures := runner.RunToolBefore(context.Background(), ev)
	if decision.Deny || len(failures) != 0 {
		t.Fatalf("decision = %+v failures=%v", decision, failures)
	}
	if ev.Call.Name != "write" || ev.Call.ID != "c1" || string(ev.Call.Arguments) != `{"path":"b"}` {
		t.Fatalf("event call = %+v", ev.Call)
	}
}

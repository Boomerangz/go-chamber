package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestProviderCountReplacesEstimatedPrefix(t *testing.T) {
	replay := `[{"encrypted_content":"` + strings.Repeat("x", 40000) + `"}]`
	history := []domain.ModelMessage{
		{Role: "user", Text: "inspect"},
		{Role: "assistant", Replay: domain.ModelReplay{Data: []byte(replay)}},
		{Role: "tool", Text: strings.Repeat("a", 2000)},
		{Role: "assistant", Text: "next"},
		{Role: "tool", Text: strings.Repeat("b", 400)},
	}
	r := NewNativeRuntime(NativeRuntimeConfig{Conversation: domain.Conversation{Model: "m", Messages: history}, Instructions: strings.Repeat("s", 1000), ContextWindow: 10000})
	t.Cleanup(func() { _ = r.Close() })
	ctx := t.Context()
	r.measuredModel = "m"
	if !r.needsCompaction(ctx) {
		t.Fatal("missing fallback before first measurement")
	}
	for _, input := range []int{2000, 12, 6100} {
		r.measure(domain.ModelUsage{Input: int64(input)}, 3)
		want := input + estimateTokens(history[3:])
		s := r.contextSnapshot(ctx)
		if s.Used != want || r.contextTokens(ctx) != want || r.needsCompaction(ctx) != (want > 6000) {
			t.Fatalf("want %d including new messages, got %+v", want, s)
		}
		if s.User+s.Assistant+s.Tools+s.Other != want || min(s.User, s.Assistant, s.Tools, s.Other) < 0 || s.Tools < 104 || input == 2000 && s.Tools != 608 {
			t.Fatalf("invalid breakdown: %+v", s)
		}
	}
	if string(history[1].Replay.Data) != replay {
		t.Fatal("provider replay changed")
	}
	r.measuredModel = "other"
	if r.contextTokens(ctx) != estimateTokens(history) || r.contextSnapshot(ctx).Used <= estimateTokens(history) {
		t.Fatal("used a measurement from a different model")
	}
}

func TestNativeContextStatusUsesPanelEstimate(t *testing.T) {
	var output string
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		last := req.Messages[len(req.Messages)-1]
		if last.Role == "user" {
			return domain.ModelResult{Message: call("check", "context_status", `{}`), Usage: domain.ModelUsage{Input: 4200}}, nil
		}
		output = last.Text
		return domain.ModelResult{Message: domain.ModelMessage{Text: "done"}}, nil
	})
	r := nativeTestRuntime(t, model, &nativeTestTools{permission: true}, &nativeMemory{})
	r.cfg.ContextWindow = 10000
	if err := r.Send(t.Context(), "t", "check usage"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	var status struct {
		Used, Window, Remaining int
		Percent                 float64
	}
	if json.Unmarshal([]byte(output), &status) != nil || status.Window != 10000 || status.Used < 4200 || status.Remaining != 10000-status.Used || status.Percent < 42 || status.Percent >= 43 {
		t.Fatalf("unexpected context estimate %q", output)
	}
	for _, ev := range events {
		if ev.Usage != nil && ev.Usage.Context != nil && ev.Usage.Context.Used == status.Used {
			return
		}
	}
	t.Fatal("estimate differs from context panel")
}

func TestNativeContextCompactContinuesWithFocusedSummary(t *testing.T) {
	const focus = "Keep changed paths per completed todo"
	var steps, summaries int
	model := nativeModelFunc(func(ctx context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		if strings.HasPrefix(req.Instructions, "Summarize") {
			if _, ok := ctx.Deadline(); ok {
				t.Error("model request inherited a short local-tool timeout")
			}
			summaries++
			if len(req.Tools) != 0 || strings.Contains(req.Instructions, focus) || !strings.Contains(req.Instructions, "## Objective") || !strings.Contains(req.Messages[len(req.Messages)-1].Text, focus) || req.Messages[len(req.Messages)-2].CallID != "done" {
				t.Error("summary needs a separate focus, mandatory sections and only completed steps")
			}
			return domain.ModelResult{Message: domain.ModelMessage{Text: "Fix parser. Step 1: parser.go"}, Usage: domain.ModelUsage{Input: 1200}}, nil
		}
		steps++
		switch steps {
		case 1:
			return domain.ModelResult{Message: call("patch", "apply_patch", `{"input":"*** Begin Patch\n*** Update File: parser.go\n@@\n-a\n+b\n*** End Patch","dry_run":false}`)}, nil
		case 2:
			return domain.ModelResult{Message: call("done", "todo_write", `{"todos":[{"status":"completed","content":"Edit parser"},{"status":"pending","content":"Test parser"}]}`)}, nil
		case 3:
			return domain.ModelResult{Message: call("shrink", "context_compact", `{"prompt":"`+focus+`"}`)}, nil
		}
		m := req.Messages
		if len(m) != 3 || !m[0].Summary || !strings.Contains(m[0].Text, "Test parser") || !strings.Contains(m[0].Text, "Modified: parser.go") || m[1].ToolCalls[0].ID != "shrink" || m[2].CallID != "shrink" || !strings.Contains(m[2].Text, `"compacted":true`) {
			t.Errorf("unexpected continuation: %d messages, last: %s", len(m), m[len(m)-1].Text)
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: "continued"}}, nil
	})
	repo := &nativeMemory{}
	r := nativeTestRuntime(t, model, &nativeTestTools{name: "apply_patch"}, repo)
	if err := r.Send(t.Context(), "t", "Fix parser. "+strings.Repeat("details ", 500)); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	saved, _ := repo.LoadConversation(t.Context(), "native")
	if end := events[len(events)-1].Result; end.IsError || summaries != 1 || len(saved.Messages) != 4 || saved.Usage.InputTokens != 1200 || len(saved.Todos) != 2 || !slices.Equal(saved.Messages[0].Compaction.Modified, []string{"parser.go"}) {
		t.Fatalf("result=%+v summaries=%d messages=%d usage=%+v", end, summaries, len(saved.Messages), saved.Usage)
	}
}

func TestNativeContextCompactUpdatesSummaryAndStopsAtGoalBudget(t *testing.T) {
	model := &goalModel{reply: func(n int, req domain.ModelRequest) (domain.ModelResult, error) {
		switch n {
		case 1, 4:
			return domain.ModelResult{Message: call("work", "write", `{"path":"file.go"}`)}, nil
		case 2, 5:
			return domain.ModelResult{Message: call("shrink", "context_compact", `{"prompt":"keep paths"}`)}, nil
		case 3, 6:
			if len(req.Tools) != 0 || !strings.Contains(req.Messages[len(req.Messages)-1].Text, "keep paths") {
				t.Error("missing focused summary request")
			}
			if n == 6 && !strings.HasPrefix(req.Messages[0].Text, "Earlier summary:") {
				t.Error("first checkpoint wasn't updated")
			}
			return domain.ModelResult{Message: domain.ModelMessage{Text: "Step: file.go"}, Usage: domain.ModelUsage{Input: 50}}, nil
		default:
			t.Error("continued beyond the goal budget")
			return domain.ModelResult{Message: domain.ModelMessage{Text: "stop"}}, nil
		}
	}}
	tools := &nativeTestTools{exec: func(context.Context, domain.ModelToolCall) (string, error) {
		return strings.Repeat("output ", 500), nil
	}}
	repo := &nativeMemory{}
	r := nativeTestRuntime(t, model, tools, repo)
	r.cfg.Conversation.Goal = &domain.Goal{Objective: "Fix the parser", Status: domain.GoalPaused, TokenBudget: 100}
	if err := r.Send(t.Context(), "t", "/goal resume"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	g, reported := reportedGoal(events)
	saved, _ := repo.LoadConversation(t.Context(), "native")
	if !reported || g.Status != domain.GoalBudgetLimited || g.TokensUsed != 100 || len(saved.Messages) != 3 || !strings.Contains(saved.Messages[0].Text, "Fix the parser") || saved.Messages[2].CallID != "shrink" {
		t.Fatalf("goal=%+v saved messages=%d", g, len(saved.Messages))
	}
}

func TestNativeContextCompactKeepsHistoryOnFailure(t *testing.T) {
	for mode, want := range map[string]string{"offline": "offline", "batch": "alone", "nothing": `"compacted":false`, "invalid": "invalid"} {
		t.Run(mode, func(t *testing.T) {
			var summaries int
			model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
				if strings.HasPrefix(req.Instructions, "Summarize") {
					summaries++
					return domain.ModelResult{}, errors.New("offline")
				}
				if req.Messages[len(req.Messages)-1].Role == "user" {
					msg := call("shrink", "context_compact", `{}`)
					if mode == "batch" {
						msg.ToolCalls = append(msg.ToolCalls, call("check", "context_status", `{}`).ToolCalls...)
					}
					if mode == "invalid" {
						msg.ToolCalls[0].Arguments = []byte(`{"prompt":12}`)
					}
					return domain.ModelResult{Message: msg}, nil
				}
				return domain.ModelResult{Message: domain.ModelMessage{Text: "ok"}}, nil
			})
			r := nativeTestRuntime(t, model, &nativeTestTools{}, &nativeMemory{})
			if mode != "nothing" {
				r.cfg.Conversation.Messages = []domain.ModelMessage{{Role: "user", Text: strings.Repeat("old", 1000)}, {Role: "assistant", Text: "done"}}
			}
			if err := r.Send(t.Context(), "t", "keep this request"); err != nil {
				t.Fatal(err)
			}
			events := nativeEnd(t, r)
			m := r.cfg.Conversation.Messages
			if events[len(events)-1].Result.IsError || m[0].Summary || (summaries == 1) != (mode == "offline") || !slices.ContainsFunc(m, func(msg domain.ModelMessage) bool { return msg.Text == "keep this request" }) {
				t.Fatalf("history lost or wrong number of summary calls: %d", summaries)
			}
			if !slices.ContainsFunc(m, func(msg domain.ModelMessage) bool { return msg.CallID == "shrink" && strings.Contains(msg.Text, want) }) {
				t.Fatalf("missing %q in result", want)
			}
		})
	}
}

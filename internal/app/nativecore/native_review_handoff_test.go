package nativecore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeReviewHandoffUsesTheWorkingConversationWithoutExecutingTools(t *testing.T) {
	for _, withCall := range []bool{false, true} {
		name := "brief"
		if withCall {
			name = "unexpected tool call"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			repo := &nativeMemory{}
			model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
				if req.Model != "test:source" || req.Effort != "high" || len(req.Tools) != 0 || len(req.Messages) != 2 || req.Messages[0].Text != "Only change the staged wording." {
					t.Errorf("handoff used wrong model request: %+v", req)
				}
				msg := domain.ModelMessage{Text: "The wording change is intentional."}
				if withCall {
					msg.ToolCalls = []domain.ModelToolCall{{ID: "bad", Name: "write", Arguments: json.RawMessage(`{}`)}}
				}
				return domain.ModelResult{Message: msg, Usage: domain.ModelUsage{Input: 20, Output: 5}}, emit(domain.ModelDelta{Text: msg.Text})
			})
			tools := &nativeTestTools{}
			r := NewNativeRuntime(NativeRuntimeConfig{
				SessionID: "working", Model: model, Tools: tools, Repo: repo, PermissionMode: "full-access",
				Conversation: domain.Conversation{ID: "working-native", Model: "test:source", Effort: "high",
					Messages: []domain.ModelMessage{{Role: "user", Text: "Only change the staged wording."}}},
			})
			t.Cleanup(func() { _ = r.Close() })
			done := make(chan domain.TurnResult, 1)
			if err := r.SendReviewHandoff(ctx, "review-brief", "Prepare a handoff for a code reviewer.", done); err != nil {
				t.Fatal(err)
			}
			events := nativeEnd(t, r)
			result := events[len(events)-1].Result
			if !withCall {
				marked := false
				for _, event := range events {
					if item := event.Item; item != nil && item.Kind == domain.ItemAssistantMessage && item.Status == domain.ItemCompleted {
						marked = item.Name == "review_handoff"
					}
				}
				if !marked {
					t.Fatal("completed handoff is indistinguishable from an implementation reply")
				}
			}
			select {
			case reported := <-done:
				if reported.Text != result.Text || reported.IsError != result.IsError {
					t.Fatalf("callback %+v, event %+v", reported, result)
				}
			case <-time.After(time.Second):
				t.Fatal("missing handoff result")
			}
			saved, err := repo.LoadConversation(ctx, "working-native")
			if err != nil || saved.Busy || tools.calls != 0 || saved.Usage.InputTokens != 20 || result.InputTokens != 20 || result.OutputTokens != 5 || result.IsError != withCall {
				t.Fatalf("result=%+v, conversation=%+v, tool calls=%d, load=%v", result, saved, tools.calls, err)
			}
			if withCall && (len(saved.Messages) != 2 || !strings.Contains(result.Error, "tool")) {
				t.Fatalf("bad handoff entered the journal: %+v, result=%+v", saved.Messages, result)
			}
			if !withCall && (len(saved.Messages) != 3 || saved.Messages[2].Text != result.Text) {
				t.Fatalf("brief was not journaled: %+v, result=%+v", saved.Messages, result)
			}
		})
	}
}

func TestNativeReviewHandoffCancelsOnlyItsSourceTurn(t *testing.T) {
	started := make(chan struct{})
	model := nativeModelFunc(func(ctx context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		if len(req.Tools) != 0 {
			return domain.ModelResult{Message: domain.ModelMessage{Text: "An ordinary follow-up works"}}, nil
		}
		close(started)
		<-ctx.Done()
		return domain.ModelResult{}, ctx.Err()
	})
	r := nativeTestRuntime(t, model, &nativeTestTools{}, &nativeMemory{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan domain.TurnResult, 1)
	if err := r.SendReviewHandoff(ctx, "review-brief", "Prepare a handoff for a code reviewer.", done); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handoff did not start")
	}
	cancel()
	events := nativeEnd(t, r)
	if !events[len(events)-1].Result.Stopped {
		t.Fatal("cancelled handoff did not stop")
	}
	if err := r.Send(context.Background(), "next", "follow up"); err != nil {
		t.Fatal(err)
	}
	events = nativeEnd(t, r)
	if got := events[len(events)-1].Result.Text; got != "An ordinary follow-up works" {
		t.Fatalf("follow-up result = %q", got)
	}
}

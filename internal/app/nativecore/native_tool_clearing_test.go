package nativecore

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// toolSteps builds a user prompt followed by one call and result per output.
func toolSteps(name string, outputs ...string) []domain.ModelMessage {
	history := []domain.ModelMessage{{Role: "user", Text: "task"}}
	for i, output := range outputs {
		id := fmt.Sprint(i)
		history = append(history,
			domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: id, Name: name, Arguments: []byte(`{"path":"f` + id + `"}`)}}},
			domain.ModelMessage{Role: "tool", CallID: id, Text: output})
	}
	return history
}

func TestNativeClearsOldToolOutputsAndKeepsTheRecentOnes(t *testing.T) {
	big := strings.Repeat("x", 4000) // About a thousand tokens.
	history := toolSteps("read", big, big, big, big)
	got, count, _ := clearToolOutputs(history, 1500, 500)
	if count != 2 {
		t.Fatal("nothing was cleared")
	}
	for i, want := range map[int]bool{2: true, 4: true, 6: false, 8: false} {
		if got[i].Cleared != want || (got[i].Text == big) == want {
			t.Fatalf("message %d: cleared=%v text=%.40q", i, got[i].Cleared, got[i].Text)
		}
	}
	if got[2].Text != clearedToolOutput || got[2].CallID != "0" || got[1].ToolCalls[0].ID != "0" {
		t.Fatalf("a cleared result must keep its call: %+v %+v", got[1], got[2])
	}
	if history[2].Cleared || history[2].Text != big {
		t.Fatal("clearing changed the caller's history")
	}
}

func TestNativeToolClearingKeepsSmallOutputsAndAnswers(t *testing.T) {
	big := strings.Repeat("x", 4000)
	history := append(toolSteps("read", "Wrote main.go", big), toolSteps("read", big, big)[1:]...)
	history[3].ToolCalls[0].Name = "ask_user"
	history[1].ToolCalls[0].ID, history[2].CallID = "small", "small"
	history[3].ToolCalls[0].ID, history[4].CallID = "answer", "answer"
	got, count, _ := clearToolOutputs(history, 1500, 0)
	if count != 0 {
		t.Fatalf("an edit receipt and the user's answer are not worth clearing: %+v", got)
	}
}

func TestNativeToolClearingWaitsUntilItFreesEnough(t *testing.T) {
	big := strings.Repeat("x", 4000)
	history := toolSteps("read", big, big, big)
	if _, count, _ := clearToolOutputs(history, 1500, 1200); count != 0 {
		t.Fatal("clearing one output breaks the prompt cache for less than the minimum")
	}
	cleared, _, _ := clearToolOutputs(toolSteps("read", big, big, big, big), 1500, 500)
	if _, count, _ := clearToolOutputs(cleared, 1500, 1); count != 0 {
		t.Fatal("already cleared outputs were counted again")
	}
}

func TestNativeClearsOldToolOutputsBeforeSummarizing(t *testing.T) {
	script := &compactionScript{reads: 6, summarize: func(domain.ModelRequest) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: "summary"}}, nil
	}}
	// About 1,500 tokens a result in a 10,000-token window.
	result, _ := runCompactionTurn(t, script, 10000, 6000, nil)
	if result.IsError || script.summaries != 0 {
		t.Fatalf("clearing old outputs should have been enough: error=%q summaries=%d", result.Error, script.summaries)
	}
	got := script.last.Messages
	if len(got) != 13 {
		t.Fatalf("messages=%d", len(got))
	}
	for i := 2; i <= 12; i += 2 {
		if want := i <= 8; got[i].Cleared != want {
			t.Fatalf("result %d: cleared=%v, want %v", i, got[i].Cleared, want)
		}
	}
}

func TestNativeToolClearingAccounting(t *testing.T) {
	big := strings.Repeat("x", 4000)
	repo := &nativeMemory{fail: true}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", ContextWindow: 6000, Conversation: domain.Conversation{ID: "n", Messages: toolSteps("read", big, big, big, big)}, Repo: repo})
	t.Cleanup(func() { _ = r.Close() })
	before := estimateTokens(r.cfg.Conversation.Messages)
	if err := r.clearOldToolOutputs(t.Context()); err == nil || r.cfg.Conversation.Usage.ToolClearings != 0 || r.cfg.Conversation.Messages[2].Cleared {
		t.Fatal("failed save must not commit clearing or counters")
	}
	repo.fail = false
	for range 2 {
		if err := r.clearOldToolOutputs(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	saved, _ := repo.LoadConversation(t.Context(), "n")
	u := r.contextSnapshot(t.Context()).Accounting
	if u != saved.Usage || u.ToolClearings != 1 || u.ClearedToolOutputs != 2 || u.FreedToolTokens != before-estimateTokens(saved.Messages) {
		t.Fatalf("unexpected clearing totals: %+v", u)
	}
	status, err := r.executeContextTool(t.Context(), domain.ModelToolCall{Name: "context_status", Arguments: []byte(`{}`)})
	if err != nil || !strings.Contains(status, `"clearedToolOutputs":2`) || !strings.Contains(status, fmt.Sprintf(`"freedToolTokens":%d`, u.FreedToolTokens)) {
		t.Fatalf("context_status: %s %v", status, err)
	}
}

func TestNativeToolClearingForgetsTheStaleProviderCount(t *testing.T) {
	script := &compactionScript{reads: 6, summarize: func(domain.ModelRequest) (domain.ModelResult, error) {
		return domain.ModelResult{Message: domain.ModelMessage{Text: "summary"}}, nil
	}}
	reported := nativeModelFunc(func(ctx context.Context, req domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
		res, err := script.Stream(ctx, req, emit)
		res.Usage.Input = int64(estimateTokens(req.Messages) + 100)
		return res, err
	})
	tools := &nativeTestTools{exec: func(context.Context, domain.ModelToolCall) (string, error) {
		return strings.Repeat("x", 6000), nil
	}}
	repo := &nativeMemory{}
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", ContextWindow: 10000, Conversation: domain.Conversation{ID: "n"}, Model: reported, Tools: tools, Repo: repo})
	t.Cleanup(func() { _ = r.Close() })
	if err := r.Send(context.Background(), "t", "task"); err != nil {
		t.Fatal(err)
	}
	events := nativeEnd(t, r)
	if events[len(events)-1].Result.IsError || script.summaries != 0 {
		t.Fatalf("the count from before clearing set off a summary: summaries=%d", script.summaries)
	}
	saved, _ := repo.LoadConversation(context.Background(), "n")
	if !saved.Messages[2].Cleared {
		t.Fatal("the cleared output was not saved")
	}
}

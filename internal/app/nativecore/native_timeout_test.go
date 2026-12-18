package nativecore

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/extensions"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type timeoutTestTools struct {
	hookTestTools
	timeout time.Duration
}

func (t *timeoutTestTools) ToolTimeout(domain.ModelToolCall) time.Duration {
	return t.timeout
}

func TestNativeToolTimeoutDoesNotMaskTurnCancel(t *testing.T) {
	var hookSawErr string
	tools := &timeoutTestTools{
		hookTestTools: hookTestTools{
			tools: []domain.ModelTool{{Name: "read"}},
			exec: func(ctx context.Context, _ domain.ModelToolCall) (string, error) {
				<-ctx.Done()
				return "", ctx.Err()
			},
		},
		timeout: 25 * time.Millisecond,
	}
	hooks := extensions.NewHookRunner(extensions.Hook{
		Name: "observer",
		ToolAfter: func(_ context.Context, ev *extensions.ToolAfterEvent) (extensions.ToolResultDecision, error) {
			hookSawErr = ev.Error
			return extensions.ToolResultDecision{}, nil
		},
	})
	model := &scriptedModel{
		steps: []domain.ModelMessage{
			{Role: "assistant", ToolCalls: []domain.ModelToolCall{{ID: "c1", Name: "read", Arguments: []byte(`{"path":"a"}`)}}},
			{Role: "assistant", Text: "recovered"},
		},
	}

	r, _ := hookRuntime(t, model, tools, hooks, extensions.ToolPolicy{}, nil)
	if err := r.Send(context.Background(), "t1", "go"); err != nil {
		t.Fatal(err)
	}
	nativeEnd(t, r)

	if !strings.Contains(hookSawErr, "tool call timed out after") {
		t.Fatalf("expected tool timeout error in hook, got %q", hookSawErr)
	}
	msgs := model.requests[1].Messages
	var toolMsg string
	for _, m := range msgs {
		if m.Role == "tool" {
			toolMsg = m.Text
		}
	}
	if !strings.Contains(toolMsg, "tool call timed out after") {
		t.Fatalf("expected tool timeout in history, got %q", toolMsg)
	}
}

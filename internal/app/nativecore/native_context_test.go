package nativecore

import (
	"context"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeContextKeepsProviderAccountingAcrossCompaction(t *testing.T) {
	ctx := context.Background()
	repo := &nativeMemory{}
	cost := 0.0024
	history := []domain.ModelMessage{
		{Role: "user", Text: strings.Repeat("history ", 1000)},
		{Role: "assistant", Text: "Earlier answer"},
	}
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		if strings.HasPrefix(req.Instructions, "Summarize") {
			return domain.ModelResult{Message: domain.ModelMessage{Text: "Earlier findings"}, Usage: domain.ModelUsage{Input: 120, Output: 12}}, nil
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: "Answer"}, Usage: domain.ModelUsage{
			Input: 3200, Output: 40, CachedInput: 500, Reasoning: 20, CostUSD: &cost,
		}}, nil
	})
	r := NewNativeRuntime(NativeRuntimeConfig{SessionID: "s", Conversation: domain.Conversation{ID: "n", Model: "fake", Messages: history},
		Repo: repo, Model: model, Tools: &nativeTestTools{}, ContextWindow: 8000})
	defer func() { _ = r.Close() }()
	send := func(id domain.TurnID, text string) domain.NativeContext {
		t.Helper()
		if err := r.Send(ctx, id, text); err != nil {
			t.Fatal(err)
		}
		for _, event := range nativeEnd(t, r) {
			if event.Usage != nil && event.Usage.Context != nil {
				return *event.Usage.Context
			}
		}
		t.Fatal("turn did not report context")
		return domain.NativeContext{}
	}
	before := send("send", "Follow up")
	if before.Window != 8000 || before.Used < 3200 || before.Accounting.Last.Input != 3200 || before.Accounting.Last.CachedInput != 500 ||
		before.Accounting.Last.Reasoning != 20 || before.Accounting.CostUSD != cost {
		t.Fatalf("initial context %+v", before)
	}
	after := send("compact", "/compact")
	if after.Used >= before.Used || after.Accounting.Last.Input != before.Accounting.Last.Input || after.Accounting.InputTokens != 3320 ||
		after.Accounting.OutputTokens != 52 || after.Accounting.CostReports != 1 || after.Accounting.Requests != 2 ||
		after.User+after.Assistant+after.Tools+after.Other != after.Used || after.Accounting.Messages != 4 || after.Messages != 3 {
		t.Fatalf("compacted context %+v, before %+v", after, before)
	}
	saved, err := repo.LoadConversation(ctx, "n")
	if err != nil || saved.Usage.InputTokens != 3320 || saved.Usage.Last.Input != 3200 {
		t.Fatalf("durable usage %+v, %v", saved.Usage, err)
	}
}

func TestNativeContextEstimatesRolesAndOverheadWithoutProviderCounts(t *testing.T) {
	r := NewNativeRuntime(NativeRuntimeConfig{Instructions: "abc abc abc ",
		Conversation: domain.Conversation{Messages: []domain.ModelMessage{
			{Role: "user", Text: "read"},
			{Role: "assistant", Text: "tool"},
			{Role: "tool", Text: "data"},
			{Role: "user", Summary: true, Text: "note"},
			{Role: "other", Text: "extra"},
		}},
	})
	defer func() { _ = r.Close() }()
	r.reportContext(context.Background())
	select {
	case event := <-r.Events():
		context := event.Usage.Context
		if context.Window != app.DefaultContextWindow || !context.EstimatedWindow || context.Other != 13 ||
			context.User != 5 || context.Assistant != 5 || context.Tools != 5 || context.Used != 28 ||
			context.Messages != 5 || context.Accounting.Messages != 4 || context.Accounting.Requests != 0 {
			t.Fatalf("context %+v", context)
		}
	default:
		t.Fatal("context event missing")
	}
}

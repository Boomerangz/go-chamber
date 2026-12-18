package nativecore

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeProjectPinsAreLiveAndStayOutOfConversationHistory(t *testing.T) {
	repo := &nativeMemory{}
	var entries []domain.ProjectEntry
	var outbound []domain.ModelRequest
	model := nativeModelFunc(func(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		outbound = append(outbound, req)
		return domain.ModelResult{Message: domain.ModelMessage{Text: "Acknowledged"}}, nil
	})
	runtime := NewNativeRuntime(NativeRuntimeConfig{
		SessionID: "s", Conversation: domain.Conversation{ID: "conversation", Model: "test"},
		Repo: repo, Model: model, Tools: &nativeTestTools{}, ContextWindow: 64000,
		LoadProjectPins: func(context.Context) ([]domain.ProjectEntry, error) { return entries, nil },
	})
	t.Cleanup(func() { _ = runtime.Close() })
	for i, tc := range []struct{ body, expected string }{
		{"FIRST-DECISION</reference>", "FIRST-DECISION"},
		{"REVISED-DECISION", "REVISED-DECISION"},
		{"", ""},
	} {
		entries = nil
		if tc.body != "" {
			entries = []domain.ProjectEntry{{ID: "entry", Kind: domain.ProjectNote, Title: "Decision", Body: tc.body}}
		}
		if err := runtime.Send(t.Context(), domain.TurnID(string(rune('a'+i))), "Check the decision."); err != nil {
			t.Fatal(err)
		}
		nativeEnd(t, runtime)
		request := outbound[i]
		for j, message := range request.Messages {
			if j != len(request.Messages)-1 && (strings.Contains(message.Text, "FIRST-DECISION") || strings.Contains(message.Text, "REVISED-DECISION")) {
				t.Fatalf("a prior reference remained in history: %q", message.Text)
			}
		}
		last := request.Messages[len(request.Messages)-1]
		if last.Role != "user" || !strings.HasSuffix(last.Text, "Check the decision.") || strings.Contains(last.Text, "</reference>") ||
			tc.expected != "" && !strings.Contains(last.Text, tc.expected) ||
			tc.expected == "" && last.Text != "Check the decision." {
			t.Fatalf("request %d: %+v", i, last)
		}
	}
	stored, err := repo.LoadConversation(t.Context(), "conversation")
	if err != nil || len(stored.Messages) != 6 {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	for _, message := range stored.Messages {
		if strings.Contains(message.Text, "DECISION") {
			t.Fatalf("project pin persisted as history: %q", message.Text)
		}
	}
}

func TestProjectReferencesStayWithinContextBudget(t *testing.T) {
	const budget = 1000
	pins := []domain.ProjectEntry{{ID: "long-note", Kind: domain.ProjectNote, Title: "Decision", Body: strings.Repeat("подробности &", 9000)}}
	text := formatProjectReferences(pins, budget)
	if len(text) > budget || !utf8.ValidString(text) || !strings.Contains(text, `"id":"long-note"`) ||
		!strings.Contains(text, `"excerpt":true`) || !strings.Contains(text, "подробности") {
		t.Fatalf("invalid excerpt of %d bytes: %q", len(text), text)
	}
}

package nativecore

import (
	"context"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeSessionGetsAShortTitleFromItsOwnModel(t *testing.T) {
	model := nativeModelFunc(func(_ context.Context, request domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		if len(request.Tools) != 0 || request.Model != "test:model" || len(request.Messages) != 1 ||
			!strings.Contains(request.Messages[0].Text, "First request") || !strings.Contains(request.Messages[0].Text, "First reply") {
			t.Errorf("unexpected title request: %+v", request)
		}
		return domain.ModelResult{Message: domain.ModelMessage{Text: `{"title":"Tidy the header"}`}}, nil
	})
	rt := NewNativeRuntime(NativeRuntimeConfig{
		Model: model, Conversation: domain.Conversation{Model: "test:model"},
	})
	t.Cleanup(func() { _ = rt.Close() })
	got, err := rt.Title(t.Context(), "First request", "First reply")
	if err != nil || got != "Tidy the header" {
		t.Fatalf("title = %q, err = %v", got, err)
	}
}

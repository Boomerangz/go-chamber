package nativecore

import (
	"context"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/extensions"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type imageTestTools struct {
	hookTestTools
	execImg func(context.Context, domain.ModelToolCall) (string, domain.ModelImage, error)
}

func (t *imageTestTools) ExecuteImage(ctx context.Context, call domain.ModelToolCall) (string, domain.ModelImage, error) {
	if t.execImg != nil {
		return t.execImg(ctx, call)
	}
	return "", domain.ModelImage{}, nil
}

type scriptedModel struct {
	steps    []domain.ModelMessage
	requests []domain.ModelRequest
}

func (m *scriptedModel) Stream(_ context.Context, req domain.ModelRequest, emit func(domain.ModelDelta) error) (domain.ModelResult, error) {
	m.requests = append(m.requests, req)
	idx := len(m.requests) - 1
	msg := domain.ModelMessage{Role: "assistant", Text: "done"}
	if idx < len(m.steps) {
		msg = m.steps[idx]
	}
	if msg.Text != "" {
		_ = emit(domain.ModelDelta{Text: msg.Text})
	}
	return domain.ModelResult{Message: msg}, nil
}

func TestNativeReadImageDeliversUserImageMessageAndEnforcesLimit(t *testing.T) {
	tools := &imageTestTools{
		hookTestTools: hookTestTools{
			tools: []domain.ModelTool{{Name: "read_image"}},
		},
		execImg: func(_ context.Context, call domain.ModelToolCall) (string, domain.ModelImage, error) {
			return "Read image shot.png (image/png, 16 bytes).", domain.ModelImage{URL: "data:image/png;base64,AAAA"}, nil
		},
	}

	model := &scriptedModel{
		steps: []domain.ModelMessage{
			{
				Role: "assistant",
				ToolCalls: []domain.ModelToolCall{
					{ID: "c1", Name: "read_image", Arguments: []byte(`{"path":"shot.png"}`)},
				},
			},
			{Role: "assistant", Text: "I see the screenshot"},
		},
	}

	r, repo := hookRuntime(t, model, tools, nil, extensions.ToolPolicy{}, nil)
	if err := r.Send(context.Background(), "t1", "check shot.png"); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	nativeEnd(t, r)

	if len(model.requests) != 2 {
		t.Fatalf("expected 2 model requests, got %d", len(model.requests))
	}
	secondMsgs := model.requests[1].Messages
	last := secondMsgs[len(secondMsgs)-1]
	if last.Role != "user" || len(last.Images) != 1 || last.Images[0].URL != "data:image/png;base64,AAAA" {
		t.Fatalf("expected user image message at end of second request, got %+v", last)
	}
	if !strings.Contains(last.Text, "shot.png") {
		t.Fatalf("expected path in user image message text, got %q", last.Text)
	}

	conv := savedConversation(t, repo)
	foundImg := false
	for _, m := range conv.Messages {
		if m.Role == "user" && len(m.Images) == 1 && m.Images[0].URL == "data:image/png;base64,AAAA" {
			foundImg = true
		}
	}
	if !foundImg {
		t.Fatal("persisted conversation missing read_image user message")
	}
}

func TestNativeReadImageTurnCountLimit(t *testing.T) {
	tools := &imageTestTools{
		hookTestTools: hookTestTools{
			tools: []domain.ModelTool{{Name: "read_image"}},
		},
		execImg: func(_ context.Context, call domain.ModelToolCall) (string, domain.ModelImage, error) {
			return "Read image a.png (image/png, 4 bytes).", domain.ModelImage{URL: "data:image/png;base64,AAAA"}, nil
		},
	}
	calls := make([]domain.ModelToolCall, 5)
	for i := range calls {
		calls[i] = domain.ModelToolCall{ID: string(rune('a' + i)), Name: "read_image", Arguments: []byte(`{"path":"a.png"}`)}
	}
	model := &scriptedModel{
		steps: []domain.ModelMessage{
			{Role: "assistant", ToolCalls: calls},
			{Role: "assistant", Text: "handled"},
		},
	}

	r, _ := hookRuntime(t, model, tools, nil, extensions.ToolPolicy{}, nil)
	if err := r.Send(context.Background(), "t1", "read 5"); err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	nativeEnd(t, r)
	msgs := model.requests[1].Messages
	toolErrors := 0
	for _, m := range msgs {
		if m.Role == "tool" && strings.Contains(m.Text, "too many images in one turn") {
			toolErrors++
		}
	}
	if toolErrors != 1 {
		t.Fatalf("expected 1 image limit tool error, got %d", toolErrors)
	}
}

package nativecore

import (
	"context"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func (r *NativeRuntime) appendContextMessage(message domain.ModelMessage) {
	r.cfg.Conversation.Messages = append(r.cfg.Conversation.Messages, message)
	r.cfg.Conversation.Usage.Messages++
}

func (r *NativeRuntime) reportContext(ctx context.Context) {
	snapshot := r.contextSnapshot(ctx)
	usage := domain.Usage{Context: &snapshot}
	r.Emit(domain.Event{Type: domain.EventUsage, Usage: &usage})
}

func (r *NativeRuntime) contextSnapshot(ctx context.Context) domain.NativeContext {
	profile := app.NativeTurnModelFromContext(ctx, r.cfg.SessionID, r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.ContextWindow)
	history := r.messagesForModel(r.cfg.Conversation.Messages, profile.Model)
	snapshot := domain.NativeContext{
		Model: profile.Model, Window: turnModelWindowSize(profile), EstimatedWindow: profile.Window <= 0,
		Accounting: r.cfg.Conversation.Usage, Messages: len(history),
	}
	for i, message := range history {
		size := estimateTokens(history[i : i+1])
		switch {
		case message.Summary:
			snapshot.Other += size
		case message.Role == "user":
			snapshot.User += size
		case message.Role == "assistant":
			snapshot.Assistant += size
		case message.Role == "tool":
			snapshot.Tools += size
		default:
			snapshot.Other += size
		}
	}
	used := snapshot.User + snapshot.Assistant + snapshot.Tools + snapshot.Other
	overhead := (len(r.cfg.Instructions) + len(r.projectReferences)) / 4
	if r.cfg.Tools != nil {
		for _, tool := range r.definitions() {
			overhead += (len(tool.Name) + len(tool.Description) + len(tool.Parameters)) / 4
		}
	}
	snapshot.Used = max(used+overhead, r.contextTokens(ctx))
	snapshot.Other += snapshot.Used - used
	return snapshot
}

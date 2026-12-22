package nativecore

import (
	"context"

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
	profile := r.modelFor(ctx)
	history := r.messagesForModel(r.cfg.Conversation.Messages, profile.Model)
	snapshot := domain.NativeContext{
		Model: profile.Model, Window: turnModelWindowSize(profile), EstimatedWindow: profile.Window <= 0,
		Accounting: r.cfg.Conversation.Usage, Messages: len(history),
	}
	snapshot.Other = (len(r.cfg.Instructions) + len(r.projectReferences)) / 4
	if r.cfg.Tools != nil {
		for _, tool := range r.definitions() {
			snapshot.Other += (len(tool.Name) + len(tool.Description) + len(tool.Parameters)) / 4
		}
	}
	if r.hasMeasurement(profile.Model, len(history)) {
		replay := addContextMessages(&snapshot, history[:r.measuredAt])
		fitContextPrefix(&snapshot, r.measured, replay)
		history = history[r.measuredAt:]
	}
	addContextMessages(&snapshot, history)
	snapshot.Used = snapshot.User + snapshot.Assistant + snapshot.Tools + snapshot.Other
	return snapshot
}

func addContextMessages(snapshot *domain.NativeContext, history []domain.ModelMessage) int {
	replay := 0
	for i, message := range history {
		size := estimateTokens(history[i : i+1])
		switch {
		case message.Summary:
			snapshot.Other += size
		case message.Role == "user":
			snapshot.User += size
		case message.Role == "assistant":
			snapshot.Assistant += size
			if len(message.Replay.Data) > 0 {
				replay += size
			}
		case message.Role == "tool":
			snapshot.Tools += size
		default:
			snapshot.Other += size
		}
	}
	return replay
}

func fitContextPrefix(s *domain.NativeContext, measured, replay int) {
	estimate := s.User + s.Assistant + s.Tools + s.Other
	trim := min(replay, max(0, estimate-measured))
	s.Assistant -= trim
	estimate -= trim
	if estimate > measured {
		s.User = s.User * measured / estimate
		s.Assistant = s.Assistant * measured / estimate
		s.Tools = s.Tools * measured / estimate
	}
	s.Other = measured - s.User - s.Assistant - s.Tools
}

package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeTurnModelKey struct{}

type nativeTurnModel struct {
	session domain.SessionID
	model   string
	effort  string
	window  int
}

func (m *Manager) resolveNativeTurnModel(ctx context.Context, id domain.SessionID, model, effort string) (nativeTurnModel, error) {
	models, err := m.Models(ctx, domain.AgentNative)
	if err != nil {
		return nativeTurnModel{}, err
	}
	at := slices.IndexFunc(models, func(item ModelInfo) bool { return item.ID == model })
	if at < 0 {
		return nativeTurnModel{}, fmt.Errorf("%w: unknown Native model %q", domain.ErrInvalidModel, model)
	}
	if effort != "" && !slices.Contains(models[at].Efforts, effort) {
		return nativeTurnModel{}, fmt.Errorf("%w: reasoning effort %q is unavailable for %q", domain.ErrInvalidModel, effort, model)
	}
	return nativeTurnModel{session: id, model: model, effort: effort, window: models[at].ContextWindow}, nil
}

func (r *NativeRuntime) modelFor(ctx context.Context) nativeTurnModel {
	if override, ok := ctx.Value(nativeTurnModelKey{}).(nativeTurnModel); ok && override.session == r.cfg.SessionID {
		return override
	}
	return nativeTurnModel{session: r.cfg.SessionID, model: r.cfg.Conversation.Model, effort: r.cfg.Conversation.Effort, window: r.cfg.ContextWindow}
}

func (r *NativeRuntime) messagesForModel(messages []domain.ModelMessage, model string) []domain.ModelMessage {
	var filtered []domain.ModelMessage
	for i, message := range messages {
		if len(message.Replay.Data) == 0 {
			continue
		}
		sourceModel := message.Replay.Model
		if sourceModel == "" {
			sourceModel = r.cfg.Conversation.Model // Legacy history was tied to the session's model.
		}
		if sourceModel != model {
			if filtered == nil {
				filtered = slices.Clone(messages)
			}
			filtered[i].Replay = domain.ModelReplay{}
		}
	}
	if filtered != nil {
		return filtered
	}
	return messages
}

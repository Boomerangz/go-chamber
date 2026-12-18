package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeTurnModelKey struct{}

// NativeTurnModel carries a per-turn model/effort/context-window override.
type NativeTurnModel struct {
	Session domain.SessionID
	Model   string
	Effort  string
	Window  int
}

func (m *Manager) resolveNativeTurnModel(ctx context.Context, id domain.SessionID, model, effort string) (NativeTurnModel, error) {
	models, err := m.Models(ctx, domain.AgentNative)
	if err != nil {
		return NativeTurnModel{}, err
	}
	at := slices.IndexFunc(models, func(item ModelInfo) bool { return item.ID == model })
	if at < 0 {
		return NativeTurnModel{}, fmt.Errorf("%w: unknown Native model %q", domain.ErrInvalidModel, model)
	}
	if effort != "" && !slices.Contains(models[at].Efforts, effort) {
		return NativeTurnModel{}, fmt.Errorf("%w: reasoning effort %q is unavailable for %q", domain.ErrInvalidModel, effort, model)
	}
	return NativeTurnModel{Session: id, Model: model, Effort: effort, Window: models[at].ContextWindow}, nil
}

// WithNativeTurnModel attaches a per-turn model override to ctx.
func WithNativeTurnModel(ctx context.Context, model NativeTurnModel) context.Context {
	return context.WithValue(ctx, nativeTurnModelKey{}, model)
}

// LookupNativeTurnModel returns the per-turn model override for sessionID when present in ctx.
func LookupNativeTurnModel(ctx context.Context, sessionID domain.SessionID) (NativeTurnModel, bool) {
	override, ok := ctx.Value(nativeTurnModelKey{}).(NativeTurnModel)
	return override, ok && override.Session == sessionID
}

// NativeTurnModelFromContext returns the per-turn model override in ctx for sessionID, or the fallback.
func NativeTurnModelFromContext(ctx context.Context, sessionID domain.SessionID, model, effort string, window int) NativeTurnModel {
	if override, ok := ctx.Value(nativeTurnModelKey{}).(NativeTurnModel); ok && override.Session == sessionID {
		return override
	}
	return NativeTurnModel{Session: sessionID, Model: model, Effort: effort, Window: window}
}

// MessagesForModel clears provider-specific replay blobs produced by a different model.
func MessagesForModel(messages []domain.ModelMessage, conversationModel, model string) []domain.ModelMessage {
	var filtered []domain.ModelMessage
	for i, message := range messages {
		if len(message.Replay.Data) == 0 {
			continue
		}
		sourceModel := message.Replay.Model
		if sourceModel == "" {
			sourceModel = conversationModel // Legacy history was tied to the session's model.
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

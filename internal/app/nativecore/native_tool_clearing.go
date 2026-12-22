package nativecore

import (
	"context"
	"slices"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// clearedToolOutput stands in for a tool result dropped from the context.
const clearedToolOutput = "[Earlier tool output cleared to save context; run the tool again if you need it.]"

// minClearedTokens is the smallest result worth clearing: a short receipt
// costs about as much as the note that would replace it.
const minClearedTokens = 250

// keptToolOutputs are results the model cannot get back by calling again.
var keptToolOutputs = map[string]bool{"ask_user": true, planTool.Name: true}

// clearToolOutputs replaces older tool results with a short note, keeping the
// newest results worth protect tokens whole. It clears only when that frees
// at least least tokens, so the cached prompt prefix changes rarely. The
// caller's history is left untouched.
func clearToolOutputs(history []domain.ModelMessage, protect, least int) ([]domain.ModelMessage, int, int) {
	names := map[string]string{}
	for _, message := range history {
		for _, call := range message.ToolCalls {
			names[call.ID] = call.Name
		}
	}
	note := estimateTokens([]domain.ModelMessage{{Role: "tool", Text: clearedToolOutput}})
	var clear []int
	protected, freed := 0, 0
	for i := len(history) - 1; i >= 0; i-- {
		message := history[i]
		if message.Role != "tool" || message.Cleared {
			continue
		}
		size := estimateTokens(history[i : i+1])
		if protected < protect {
			protected += size
			continue
		}
		if size < minClearedTokens || keptToolOutputs[names[message.CallID]] {
			continue
		}
		clear = append(clear, i)
		freed += size - note
	}
	if freed <= 0 || freed < least {
		return history, 0, 0
	}
	cleared := slices.Clone(history)
	for _, i := range clear {
		cleared[i].Text, cleared[i].Cleared = clearedToolOutput, true
	}
	return cleared, len(clear), freed
}

// clearOldToolOutputs runs at the compaction threshold, before any summary:
// dropping old outputs costs no model call and often is enough on its own.
func (r *NativeRuntime) clearOldToolOutputs(ctx context.Context) error {
	cfg := r.compactionConfig(ctx)
	if !cfg.ClearToolOutputs || !r.atCompactionThreshold(ctx, cfg) {
		return nil
	}
	window := turnModelWindowSize(r.modelFor(ctx))
	history := r.cfg.Conversation.Messages
	cleared, count, freed := clearToolOutputs(history, window/4, window/20)
	if count == 0 {
		return nil
	}
	before := r.cfg.Conversation.Usage
	r.cfg.Conversation.Messages = cleared
	r.cfg.Conversation.Usage.ToolClearings++
	r.cfg.Conversation.Usage.ClearedToolOutputs += count
	r.cfg.Conversation.Usage.FreedToolTokens += freed
	if err := r.persist(); err != nil {
		r.cfg.Conversation.Messages = history
		r.cfg.Conversation.Usage = before
		return err
	}
	// The provider counted the outputs that are gone now.
	r.measured, r.measuredAt = 0, 0
	return nil
}

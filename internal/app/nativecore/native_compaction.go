package nativecore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

const (
	// imageTokens is a rough cost of one image: its base64 bytes say nothing
	// about what the model counts for it.
	imageTokens = 1500
	// messageTokens is the framing every message adds.
	messageTokens = 4
)

var (
	errNothingToCompact = errors.New("nothing to compact yet")
	errCompactionNoGain = errors.New("the summary was no shorter than what it replaced")
)

// estimateTokens guesses what messages cost the model: about four bytes a
// token for text, tool calls and replayed provider output (which is sent in
// place of the text), a flat cost for each image.
func estimateTokens(messages []domain.ModelMessage) int {
	n := 0
	for _, m := range messages {
		n += messageTokens + len(m.Images)*imageTokens
		if len(m.Replay.Data) > 0 && string(m.Replay.Data) != "null" {
			n += len(m.Replay.Data) / 4
			continue
		}
		n += len(m.Text) / 4
		for _, call := range m.ToolCalls {
			n += (len(call.Name) + len(call.Arguments)) / 4
		}
	}
	return n
}

func turnModelWindowSize(profile app.NativeTurnModel) int {
	if profile.Window > 0 {
		return profile.Window
	}
	return app.DefaultContextWindow
}

// contextTokens is the conversation's size in tokens: the estimate, or what
// the provider reported for the last request (instructions and tool schemas
// included) plus the estimate of what came after it, whichever is larger.
func (r *NativeRuntime) contextTokens(ctx context.Context) int {
	model := app.NativeTurnModelFromContext(ctx, r.cfg.SessionID, r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.ContextWindow).Model
	history := r.messagesForModel(r.cfg.Conversation.Messages, model)
	size := estimateTokens(history) + len(r.projectReferences)/4
	if r.measuredModel == model && r.measured > 0 && r.measuredAt <= len(history) {
		size = max(size, r.measured+estimateTokens(history[r.measuredAt:]))
	}
	return size
}

// measure records what the provider counted for a request over the first
// count messages.
func (r *NativeRuntime) measure(usage domain.ModelUsage, count int) {
	if usage.Input > 0 {
		r.measured, r.measuredAt = int(usage.Input), count
	}
}

func (r *NativeRuntime) compactionConfig(ctx context.Context) domain.NativeCompactionConfig {
	def := domain.DefaultNativeCompactionConfig()
	if r.cfg.LoadCompactionConfig == nil {
		return def
	}
	cfg, err := r.cfg.LoadCompactionConfig(ctx)
	if err != nil || cfg.Validate() != nil {
		return def
	}
	return cfg
}

// atCompactionThreshold reports whether the context has passed the configured
// percentage of the window (and retry backoff after a previous unsuccessful attempt).
func (r *NativeRuntime) atCompactionThreshold(ctx context.Context, cfg domain.NativeCompactionConfig) bool {
	size := r.contextTokens(ctx)
	window := turnModelWindowSize(app.NativeTurnModelFromContext(ctx, r.cfg.SessionID, r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.ContextWindow))
	return size > window*cfg.ThresholdPercent/100 && size >= r.compactRetryAt
}

// needsCompaction is true when auto-compaction is enabled and the context passes
// the configured threshold (default 60%), and, after an attempt that did not help,
// only once it grew by a quarter window more.
func (r *NativeRuntime) needsCompaction(ctx context.Context) bool {
	cfg := r.compactionConfig(ctx)
	if !cfg.Enabled {
		return false
	}
	return r.atCompactionThreshold(ctx, cfg)
}

// autoCompact compacts at the threshold. Only a stop ends the turn: when the
// summary fails or would not help, the turn goes on with the whole history.
func (r *NativeRuntime) autoCompact(ctx context.Context, turn domain.TurnID) error {
	profile := app.NativeTurnModelFromContext(ctx, r.cfg.SessionID, r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.ContextWindow)
	window := turnModelWindowSize(profile)
	history := r.messagesForModel(r.cfg.Conversation.Messages, profile.Model)
	err := r.compact(ctx, autoCut(history, window/4, window/10))
	if err == nil {
		r.compactRetryAt = 0
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	r.compactRetryAt = r.contextTokens(ctx) + window/4
	if !errors.Is(err, errNothingToCompact) {
		r.notice(turn, fmt.Sprintf("Context was not compacted (%v).", err))
	}
	return nil
}

// manualCut is where /compact cuts: the current task stays whole unless it
// has run long, then its last few steps do.
func manualCut(history []domain.ModelMessage) int {
	cut := 0
	for i := len(history) - 1; i > 0; i-- {
		if history[i].Role == "user" {
			cut = i
			break
		}
	}
	if cut == 0 || len(history)-cut > 16 {
		for i := len(history) - 8; i > cut; i-- {
			if history[i].Role == "assistant" || history[i].Role == "user" {
				cut = i
				break
			}
		}
	}
	return cut
}

// autoCut keeps the longest run of recent whole steps that fits keep tokens
// (at least the newest step) and summarizes the rest; it returns 0 when the
// rest is under least tokens and a summary would not pay for itself. A cut
// lands on a user or assistant message, never between a call and its result.
func autoCut(history []domain.ModelMessage, keep, least int) int {
	cut, kept := 0, 0
	for i := len(history) - 1; i > 0; i-- {
		kept += estimateTokens(history[i : i+1])
		if history[i].Role == "tool" {
			continue
		}
		if cut != 0 && kept > keep {
			break
		}
		cut = i
	}
	if cut == 0 || estimateTokens(history[:cut]) < least {
		return 0
	}
	return cut
}

// compact replaces history[:cut] with a summary, keeping the rest verbatim.
// An earlier summary at the start is updated rather than summarized again.
// The replacement is committed only after a valid summary that is shorter
// than what it replaces, and once it is saved.
func (r *NativeRuntime) compact(ctx context.Context, cut int) error {
	history := r.cfg.Conversation.Messages
	if cut <= 0 || cut >= len(history) || cut == 1 && history[0].Summary {
		return errNothingToCompact
	}
	span := slices.Clone(history[:cut])
	instructions := summaryPrompt
	earlier := span[0].Compaction
	if span[0].Summary {
		instructions = summaryUpdatePrompt
		if earlier != nil {
			span[0].Text = "Earlier summary:\n" + earlier.Notes
		}
	}
	profile := app.NativeTurnModelFromContext(ctx, r.cfg.SessionID, r.cfg.Conversation.Model, r.cfg.Conversation.Effort, r.cfg.ContextWindow)
	request := domain.ModelRequest{Model: profile.Model, Effort: profile.Effort, SessionID: r.cfg.SessionID, Instructions: instructions, Messages: append(span, domain.ModelMessage{Role: "user", Text: "Produce the continuation summary now."})}
	result, err := r.stream(ctx, request, func(domain.ModelDelta) error { return ctx.Err() })
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(result.Message.Text) == "" || len(result.Message.ToolCalls) > 0 {
		return errors.New("invalid compaction summary")
	}
	state := carryForward(earlier, history[:cut])
	state.Notes = result.Message.Text
	shown := state
	if updatesPlan(history[cut:]) {
		shown.Plan = "" // A newer plan is still in the context.
	}
	summary := domain.ModelMessage{Role: "user", Summary: true, Compaction: &state, Text: summaryText(&shown)}
	if estimateTokens([]domain.ModelMessage{summary}) >= estimateTokens(r.messagesForModel(history[:cut], profile.Model)) {
		return errCompactionNoGain
	}
	messages := append([]domain.ModelMessage{summary}, history[cut:]...)
	r.cfg.Conversation.Messages = messages
	if err = r.persist(); err != nil {
		r.cfg.Conversation.Messages = history
		return err
	}
	r.measured, r.measuredAt = 0, 0
	return nil
}

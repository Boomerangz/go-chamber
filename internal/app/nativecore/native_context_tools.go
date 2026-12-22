package nativecore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var contextStatusTool = domain.ModelTool{
	Name:        "context_status",
	Description: "Check estimated tokens used, remaining and percent of the current model window before deciding whether to compact.",
	Parameters:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
}

var contextCompactTool = domain.ModelTool{
	Name:        "context_compact",
	Description: "Call alone after a substantial todo or phase to summarize prior steps and continue in this turn. Costs a model request; avoid after small steps. Preserve the goal, constraints and unfinished work. Use prompt to prioritize details such as changed files per completed todo.",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"prompt":{"type":"string","maxLength":2000}},"additionalProperties":false}`),
}

func (r *NativeRuntime) executeContextTool(ctx context.Context, call domain.ModelToolCall) (string, error) {
	var args struct {
		Prompt string `json:"prompt"`
	}
	var target any = &args
	if call.Name == contextStatusTool.Name {
		target = &struct{}{}
	}
	raw := bytes.TrimSpace(call.Arguments)
	if !json.Valid(raw) || raw[0] != '{' {
		return "", errors.New("invalid tool arguments: expected an object")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return "", fmt.Errorf("invalid tool arguments: %w", err)
	}
	if utf8.RuneCountInString(args.Prompt) > 2000 {
		return "", errors.New("invalid prompt: maximum 2000 characters")
	}
	snapshot := r.contextSnapshot(ctx)
	if call.Name == contextStatusTool.Name {
		u := snapshot.Accounting
		return fmt.Sprintf(`{"used":%d,"window":%d,"remaining":%d,"percent":%.1f,"estimatedWindow":%t,"toolClearings":%d,"clearedToolOutputs":%d,"freedToolTokens":%d}`,
			snapshot.Used, snapshot.Window, max(0, snapshot.Window-snapshot.Used), 100*float64(snapshot.Used)/float64(snapshot.Window), snapshot.EstimatedWindow,
			u.ToolClearings, u.ClearedToolOutputs, u.FreedToolTokens), nil
	}
	history := r.cfg.Conversation.Messages
	cut := len(history) - 2
	if cut < 0 || len(history[cut].ToolCalls) != 1 || history[cut].ToolCalls[0].ID != call.ID {
		return "", errors.New("call context_compact alone in a separate step")
	}
	for cut > 0 && history[cut-1].Role == "user" {
		cut--
	}
	err := r.compact(ctx, cut, strings.TrimSpace(args.Prompt))
	if errors.Is(err, errNothingToCompact) || errors.Is(err, errCompactionNoGain) {
		return fmt.Sprintf(`{"compacted":false,"reason":%q,"used":%d}`, err.Error(), snapshot.Used), nil
	}
	if err != nil {
		return "", err
	}
	after := r.contextSnapshot(ctx)
	return fmt.Sprintf(`{"compacted":true,"before":%d,"used":%d,"window":%d}`, snapshot.Used, after.Used, after.Window), nil
}

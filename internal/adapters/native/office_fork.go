package native

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func (f *Factory) copyForkOffice(ctx context.Context, req app.StartRequest, messages []domain.ModelMessage) error {
	if !req.Fork || req.ForkOf == "" || len(req.ForkOfficeAttachments) == 0 || f.CopyForkOfficeAttachments == nil {
		return nil
	}
	ids, err := f.CopyForkOfficeAttachments(ctx, req.ForkOf, req.SessionID, req.ForkOfficeAttachments)
	if err != nil {
		return fmt.Errorf("copy Office documents into the fork: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}
	paths := make(map[string]string, len(ids))
	replacements := make([]string, 0, 4*len(ids))
	for _, id := range ids {
		original := filepath.Join(f.OfficeDir, string(req.ForkOf), id)
		fork := filepath.Join(f.OfficeDir, string(req.SessionID), id)
		paths[original] = fork
		replacements = append(replacements, strconv.Quote(original), strconv.Quote(fork), original, fork)
	}
	text := strings.NewReplacer(replacements...)
	for i := range messages {
		message := &messages[i]
		updated, reasoning := text.Replace(message.Text), text.Replace(message.Reasoning)
		changed := updated != message.Text || reasoning != message.Reasoning
		message.Text, message.Reasoning = updated, reasoning
		for j := range message.ToolCalls {
			if rebindOfficeRead(&message.ToolCalls[j], paths) {
				changed = true
			}
		}
		if changed {
			// Provider replay may contain the old text or serialized tool call.
			message.Replay = domain.ModelReplay{}
		}
	}
	return nil
}

func rebindOfficeRead(call *domain.ModelToolCall, paths map[string]string) bool {
	if call.Name != "read" {
		return false
	}
	var args map[string]json.RawMessage
	var oldPath string
	if json.Unmarshal(call.Arguments, &args) != nil || json.Unmarshal(args["path"], &oldPath) != nil {
		return false
	}
	path, ok := paths[oldPath]
	if !ok {
		return false
	}
	args["path"], _ = json.Marshal(path)
	call.Arguments, _ = json.Marshal(args)
	return true
}

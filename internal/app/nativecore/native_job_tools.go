package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	jobOutputTool = domain.ModelTool{
		Name:        "job_output",
		Description: "Read unread output from a background job started by bash(background:true). Optionally wait for completion.",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"id":{"type":"string"},
				"wait":{"type":"boolean"},
				"timeout_ms":{"type":"integer","minimum":1,"maximum":600000}
			},
			"required":["id"],
			"additionalProperties":false
		}`),
	}
	jobListTool = domain.ModelTool{
		Name:        "job_list",
		Description: "List active and recent background jobs for this session.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
	}
	jobKillTool = domain.ModelTool{
		Name:        "job_kill",
		Description: "Request cancellation of a running background job.",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"id":{"type":"string"},
				"reason":{"type":"string"}
			},
			"required":["id"],
			"additionalProperties":false
		}`),
	}
)

func (r *NativeRuntime) executeJobTool(ctx context.Context, call domain.ModelToolCall) (string, error) {
	if r.cfg.Jobs == nil {
		return "", errors.New("background jobs service is unavailable")
	}
	switch call.Name {
	case jobOutputTool.Name:
		var args struct {
			ID        string `json:"id"`
			Wait      bool   `json:"wait"`
			TimeoutMs int    `json:"timeout_ms"`
		}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		id := strings.TrimSpace(args.ID)
		if id == "" {
			return "", errors.New("job id is required")
		}
		timeout := 30 * time.Second
		if args.TimeoutMs > 0 {
			timeout = min(time.Duration(args.TimeoutMs)*time.Millisecond, 600*time.Second)
		}
		out, _, err := r.cfg.Jobs.Output(ctx, r.cfg.SessionID, id, args.Wait, timeout, r.steerNotify)
		return out, err

	case jobListTool.Name:
		var args struct{}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		list := r.cfg.Jobs.List(r.cfg.SessionID)
		if len(list) == 0 {
			return "(no background jobs)", nil
		}
		var sb strings.Builder
		for _, j := range list {
			fmt.Fprintf(&sb, "%s [%s] %s — %s\n", j.ID, j.Kind, j.Status, j.Label)
		}
		return strings.TrimSuffix(sb.String(), "\n"), nil

	case jobKillTool.Name:
		var args struct {
			ID     string `json:"id"`
			Reason string `json:"reason"`
		}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		id := strings.TrimSpace(args.ID)
		if id == "" {
			return "", errors.New("job id is required")
		}
		job, err := r.cfg.Jobs.Kill(r.cfg.SessionID, id, strings.TrimSpace(args.Reason), true)
		if err != nil {
			return "", err
		}
		if job.Terminal() {
			return fmt.Sprintf("%s already %s", job.ID, job.Status), nil
		}
		return fmt.Sprintf("cancellation requested for %s (%s)", job.ID, job.Status), nil

	default:
		return "", fmt.Errorf("unknown job tool %q", call.Name)
	}
}

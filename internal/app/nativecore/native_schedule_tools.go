package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// NativeScheduleService is the subset of ScheduledTasks needed by model schedule tools.
type NativeScheduleService interface {
	List(context.Context) ([]app.ScheduledTask, error)
	Get(context.Context, string) (app.ScheduledTask, error)
	SaveExpected(ctx context.Context, id string, expectedRevision *int64, input app.ScheduledTaskInput) (app.ScheduledTask, error)
	DeleteExpected(ctx context.Context, id string, expectedRevision *int64) error
}

var (
	scheduleListTool = domain.ModelTool{
		Name:        "schedule_list",
		Description: "List scheduled tasks with optional active filter and pagination.",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"active":{"type":"boolean"},
				"limit":{"type":"integer","minimum":1,"maximum":100},
				"offset":{"type":"integer","minimum":0}
			},
			"additionalProperties":false
		}`),
	}
	scheduleViewTool = domain.ModelTool{
		Name:        "schedule_view",
		Description: "Inspect a scheduled task by ID, including its current revision for optimistic updates.",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{"id":{"type":"string"}},
			"required":["id"],
			"additionalProperties":false
		}`),
	}
	scheduleCreateTool = domain.ModelTool{
		Name:        "schedule_create",
		Description: "Create a scheduled task (once, daily, weekly, or cron). Requires a direct human turn and user approval.",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"name":{"type":"string"},
				"prompt":{"type":"string"},
				"schedule":{
					"type":"object",
					"properties":{
						"kind":{"type":"string","enum":["once","daily","weekly","cron"]},
						"at":{"type":"string"},
						"timezone":{"type":"string"},
						"times":{"type":"array","items":{"type":"string"}},
						"days":{"type":"array","items":{"type":"integer"}},
						"cron":{"type":"string"}
					},
					"required":["kind"],
					"additionalProperties":false
				},
				"target":{"type":"string","enum":["this_session","new_session"]},
				"goal":{"type":"boolean"},
				"tokenBudget":{"type":"integer","minimum":0},
				"model":{"type":"string"},
				"effort":{"type":"string"},
				"permissionMode":{"type":"string"},
				"enabled":{"type":"boolean"}
			},
			"required":["name","prompt","schedule"],
			"additionalProperties":false
		}`),
	}
	scheduleEditTool = domain.ModelTool{
		Name:        "schedule_edit",
		Description: "Update, pause, resume, or delete a scheduled task. Requires a direct human turn, user approval, and cannot modify Markdown loop tasks.",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"id":{"type":"string"},
				"action":{"type":"string","enum":["update","pause","resume","delete"]},
				"expectedRevision":{"type":"integer"},
				"name":{"type":"string"},
				"prompt":{"type":"string"},
				"schedule":{
					"type":"object",
					"properties":{
						"kind":{"type":"string","enum":["once","daily","weekly","cron"]},
						"at":{"type":"string"},
						"timezone":{"type":"string"},
						"times":{"type":"array","items":{"type":"string"}},
						"days":{"type":"array","items":{"type":"integer"}},
						"cron":{"type":"string"}
					},
					"required":["kind"],
					"additionalProperties":false
				},
				"goal":{"type":"boolean"},
				"tokenBudget":{"type":"integer","minimum":0},
				"enabled":{"type":"boolean"}
			},
			"required":["id","action"],
			"additionalProperties":false
		}`),
	}
)

func (r *NativeRuntime) executeScheduleTool(ctx context.Context, call domain.ModelToolCall) (string, error) {
	if !r.isRootAgent() {
		return "", errors.New("a delegated subagent cannot use scheduled tasks")
	}
	if r.cfg.Schedules == nil {
		return "", errors.New("scheduled tasks service is unavailable")
	}

	switch call.Name {
	case scheduleListTool.Name:
		var args struct {
			Active *bool `json:"active"`
			Limit  int   `json:"limit"`
			Offset int   `json:"offset"`
		}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		tasks, err := r.cfg.Schedules.List(ctx)
		if err != nil {
			return "", err
		}
		var filtered []app.ScheduledTask
		for _, t := range tasks {
			if args.Active != nil && t.Enabled != *args.Active {
				continue
			}
			filtered = append(filtered, t)
		}
		sort.Slice(filtered, func(i, j int) bool { return filtered[i].ID < filtered[j].ID })
		limit := args.Limit
		if limit <= 0 {
			limit = 50
		}
		if limit > 100 {
			limit = 100
		}
		offset := max(args.Offset, 0)
		total := len(filtered)
		if offset > total {
			offset = total
		}
		end := min(offset+limit, total)
		type itemJSON struct {
			ID              string              `json:"id"`
			Name            string              `json:"name"`
			Enabled         bool                `json:"enabled"`
			NextAt          string              `json:"nextAt,omitempty"`
			Schedule        domain.TaskSchedule `json:"schedule"`
			TargetSessionID domain.SessionID    `json:"targetSessionId,omitempty"`
			Goal            bool                `json:"goal,omitempty"`
			TokenBudget     int64               `json:"tokenBudget,omitempty"`
			Revision        int64               `json:"revision"`
			Loop            string              `json:"loop,omitempty"`
		}
		items := make([]itemJSON, 0, end-offset)
		for _, t := range filtered[offset:end] {
			it := itemJSON{
				ID: t.ID, Name: t.Name, Enabled: t.Enabled, Schedule: t.Schedule,
				TargetSessionID: t.TargetSessionID, Goal: t.Goal, TokenBudget: t.TokenBudget, Revision: t.Revision,
			}
			if !t.NextAt.IsZero() {
				it.NextAt = t.NextAt.UTC().Format("2006-01-02T15:04:05Z")
			}
			if t.Loop != nil {
				it.Loop = t.Loop.Path
			}
			items = append(items, it)
		}
		b, _ := json.Marshal(map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
		return string(b), nil

	case scheduleViewTool.Name:
		var args struct {
			ID string `json:"id"`
		}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		task, err := r.cfg.Schedules.Get(ctx, strings.TrimSpace(args.ID))
		if errors.Is(err, app.ErrScheduledTaskMissing) {
			return "", fmt.Errorf("schedule_not_found: %s", args.ID)
		}
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(task)
		return string(b), nil

	case scheduleCreateTool.Name:
		if !r.turnDirectHuman {
			return "", errors.New("this schedule operation requires a direct human turn")
		}
		var args struct {
			Name        string              `json:"name"`
			Prompt      string              `json:"prompt"`
			Schedule    domain.TaskSchedule `json:"schedule"`
			Target      string              `json:"target"`
			Goal        bool                `json:"goal"`
			TokenBudget int64               `json:"tokenBudget"`
			Model       string              `json:"model"`
			Effort      string              `json:"effort"`
			Enabled     *bool               `json:"enabled"`
		}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		enabled := true
		if args.Enabled != nil {
			enabled = *args.Enabled
		}
		target := args.Target
		if target == "" {
			target = "this_session"
		}
		input := app.ScheduledTaskInput{
			Name:        args.Name,
			Prompt:      args.Prompt,
			Cwd:         r.cfg.Cwd,
			Agent:       domain.AgentNative,
			Model:       args.Model,
			Effort:      args.Effort,
			Enabled:     enabled,
			Goal:        args.Goal,
			TokenBudget: args.TokenBudget,
			Schedule:    args.Schedule,
		}
		switch target {
		case "this_session":
			input.TargetSessionID = r.cfg.SessionID
		case "new_session":
			if r.cfg.ChatWorkspace != "" {
				return "", errors.New("new scheduled sessions from a chat are not supported; use this_session")
			}
		default:
			return "", fmt.Errorf("unsupported schedule target %q", target)
		}
		created, err := r.cfg.Schedules.SaveExpected(ctx, "", nil, input)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(created)
		return string(b), nil

	case scheduleEditTool.Name:
		if !r.turnDirectHuman {
			return "", errors.New("this schedule operation requires a direct human turn")
		}
		var args struct {
			ID               string               `json:"id"`
			Action           string               `json:"action"`
			ExpectedRevision *int64               `json:"expectedRevision"`
			Name             *string              `json:"name"`
			Prompt           *string              `json:"prompt"`
			Schedule         *domain.TaskSchedule `json:"schedule"`
			Goal             *bool                `json:"goal"`
			TokenBudget      *int64               `json:"tokenBudget"`
			Enabled          *bool                `json:"enabled"`
		}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		id := strings.TrimSpace(args.ID)
		task, err := r.cfg.Schedules.Get(ctx, id)
		if errors.Is(err, app.ErrScheduledTaskMissing) {
			return "", fmt.Errorf("schedule_not_found: %s", id)
		}
		if err != nil {
			return "", err
		}
		if task.Loop != nil {
			return "", errors.New("use the loop's Markdown file to edit loop tasks")
		}
		if args.ExpectedRevision != nil && task.Revision != *args.ExpectedRevision {
			return "", fmt.Errorf("schedule_conflict: expected revision %d, current is %d", *args.ExpectedRevision, task.Revision)
		}
		if args.Action == "delete" {
			err := r.cfg.Schedules.DeleteExpected(ctx, id, args.ExpectedRevision)
			if errors.Is(err, app.ErrScheduledTaskChanged) {
				return "", errors.New("schedule_conflict: task changed concurrently")
			}
			if err != nil {
				return "", err
			}
			b, _ := json.Marshal(map[string]any{"id": id, "deleted": true})
			return string(b), nil
		}

		input := task.ScheduledTaskInput
		switch args.Action {
		case "update":
			if args.Name != nil {
				input.Name = *args.Name
			}
			if args.Prompt != nil {
				input.Prompt = *args.Prompt
			}
			if args.Schedule != nil {
				input.Schedule = *args.Schedule
			}
			if args.Goal != nil {
				input.Goal = *args.Goal
			}
			if args.TokenBudget != nil {
				input.TokenBudget = *args.TokenBudget
			}
			if args.Enabled != nil {
				input.Enabled = *args.Enabled
			}
		case "pause":
			input.Enabled = false
		case "resume":
			input.Enabled = true
		default:
			return "", fmt.Errorf("unsupported schedule_edit action %q", args.Action)
		}
		updated, err := r.cfg.Schedules.SaveExpected(ctx, id, args.ExpectedRevision, input)
		if errors.Is(err, app.ErrScheduledTaskChanged) {
			return "", errors.New("schedule_conflict: task changed concurrently")
		}
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(updated)
		return string(b), nil

	default:
		return "", fmt.Errorf("unknown schedule tool %q", call.Name)
	}
}

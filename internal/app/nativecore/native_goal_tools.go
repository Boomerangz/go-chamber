package nativecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	getGoalTool = domain.ModelTool{
		Name:        "get_goal",
		Description: "Inspect the current session goal, its status, token budget, and progress.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
	}
	createGoalTool = domain.ModelTool{
		Name:        "create_goal",
		Description: "Create an active session goal when no goal exists. Requires a direct human turn and user approval. Only the independent auditor can mark a goal complete or blocked.",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"objective":{"type":"string"},
				"tokenBudget":{"type":"integer","minimum":0}
			},
			"required":["objective"],
			"additionalProperties":false
		}`),
	}
	updateGoalTool = domain.ModelTool{
		Name:        "update_goal",
		Description: "Edit, pause, resume, or clear the current session goal. Requires a direct human turn and user approval. Cannot mark a goal complete or blocked (only the auditor can).",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"action":{"type":"string","enum":["edit","pause","resume","clear"]},
				"objective":{"type":"string"},
				"tokenBudget":{"type":"integer","minimum":0},
				"reason":{"type":"string"}
			},
			"required":["action"],
			"additionalProperties":false
		}`),
	}
)

type goalSnapshotJSON struct {
	Objective   string            `json:"objective"`
	Status      domain.GoalStatus `json:"status"`
	TokenBudget int64             `json:"tokenBudget"`
	TokensUsed  int64             `json:"tokensUsed"`
	TurnsUsed   int               `json:"turnsUsed"`
	Note        string            `json:"note,omitempty"`
}

func formatGoalJSON(g *domain.Goal) string {
	var payload struct {
		Goal *goalSnapshotJSON `json:"goal"`
	}
	if g != nil {
		payload.Goal = &goalSnapshotJSON{
			Objective:   g.Objective,
			Status:      g.Status,
			TokenBudget: g.TokenBudget,
			TokensUsed:  g.TokensUsed,
			TurnsUsed:   g.TurnsUsed,
			Note:        g.Note,
		}
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

func (r *NativeRuntime) isRootAgent() bool {
	return r.cfg.Conversation.Parent == "" && r.cfg.Conversation.Depth == 0
}

func (r *NativeRuntime) executeGoalTool(_ context.Context, call domain.ModelToolCall) (string, error) {
	if !r.isRootAgent() {
		return "", errors.New("goals are unavailable to subagents")
	}
	switch call.Name {
	case getGoalTool.Name:
		var args struct{}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		return formatGoalJSON(r.cfg.Conversation.Goal), nil

	case createGoalTool.Name:
		if !r.turnDirectHuman {
			return "", errors.New("this goal operation requires a direct human turn")
		}
		var args struct {
			Objective   string `json:"objective"`
			TokenBudget int64  `json:"tokenBudget"`
		}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		if r.cfg.Conversation.Goal != nil {
			return "", errors.New("a goal already exists; clear or update the existing goal")
		}
		goal, err := domain.NewGoal(args.Objective)
		if err != nil {
			return "", err
		}
		if args.TokenBudget < 0 {
			return "", errors.New("tokenBudget must be non-negative")
		}
		goal.SetBudget(args.TokenBudget)
		r.cfg.Conversation.Goal = goal
		r.goalMutated = true
		if err := r.persist(); err != nil {
			return "", err
		}
		r.ReportGoal()
		return formatGoalJSON(goal), nil

	case updateGoalTool.Name:
		if !r.turnDirectHuman {
			return "", errors.New("this goal operation requires a direct human turn")
		}
		var args struct {
			Action      string  `json:"action"`
			Objective   *string `json:"objective"`
			TokenBudget *int64  `json:"tokenBudget"`
			Reason      string  `json:"reason"`
		}
		dec := json.NewDecoder(strings.NewReader(string(call.Arguments)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&args); err != nil {
			return "", fmt.Errorf("invalid tool arguments: %w", err)
		}
		g := r.cfg.Conversation.Goal
		if g == nil {
			return "", errors.New("no active goal to update")
		}
		switch args.Action {
		case "edit":
			if g.Status == domain.GoalComplete {
				return "", errors.New("cannot edit a completed goal")
			}
			if args.Objective == nil && args.TokenBudget == nil {
				return "", errors.New("edit requires objective or tokenBudget")
			}
			if args.Objective != nil {
				updated, err := g.WithObjective(*args.Objective)
				if err != nil {
					return "", err
				}
				*g = *updated
			}
			if args.TokenBudget != nil {
				if *args.TokenBudget < 0 {
					return "", errors.New("tokenBudget must be non-negative")
				}
				g.SetBudget(*args.TokenBudget)
			}
		case "pause":
			if !g.Active() {
				return "", errors.New("goal is not active")
			}
			reason := strings.TrimSpace(args.Reason)
			if reason == "" {
				reason = "paused by the model"
			}
			g.Pause(reason)
		case "resume":
			if err := g.Resume(); err != nil {
				return "", err
			}
		case "clear":
			r.cfg.Conversation.Goal = nil
		default:
			return "", fmt.Errorf("unsupported update_goal action %q", args.Action)
		}
		r.goalMutated = true
		if err := r.persist(); err != nil {
			return "", err
		}
		r.ReportGoal()
		return formatGoalJSON(r.cfg.Conversation.Goal), nil

	default:
		return "", fmt.Errorf("unknown goal tool %q", call.Name)
	}
}

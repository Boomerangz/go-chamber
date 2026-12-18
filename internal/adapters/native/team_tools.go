package native

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func decodeStrictJSON(raw json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected trailing data")
	}
	return nil
}

var teamToolGroups = map[string]string{
	"team_task_create": "team",
	"team_task_list":   "team",
	"team_task_get":    "team",
	"team_task_update": "team",
}

type teamTools struct {
	base    app.NativeTools
	boards  *nativecore.TeamBoards
	session domain.SessionID
}

func (t teamTools) Definitions() []domain.ModelTool {
	tools := t.base.Definitions()
	if t.boards == nil || t.session == "" {
		return tools
	}
	return append(tools,
		domain.ModelTool{
			Name:        "team_task_create",
			Description: "Create a shared task on this Native agent tree's task board.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"subject":{"type":"string"},"description":{"type":"string"},"blockedBy":{"type":"array","items":{"type":"string"}},"writeScopes":{"type":"array","items":{"type":"string"}}},"required":["subject"],"additionalProperties":false}`),
		},
		domain.ModelTool{
			Name:        "team_task_list",
			Description: "List non-deleted tasks on this Native agent tree's shared task board (up to 100).",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["pending","in_progress","completed"]},"owner":{"type":"string","description":"Session ID, \"me\", or \"lead\"."},"unowned":{"type":"boolean"}},"additionalProperties":false}`),
		},
		domain.ModelTool{
			Name:        "team_task_get",
			Description: "Get a single task (including deleted tombstones) from this tree's shared task board.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}`),
		},
		domain.ModelTool{
			Name:        "team_task_update",
			Description: "Update a shared task using optimistic locking (expectedRevision). Actions: claim, release, complete, reopen, edit, assign (root only), delete.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},"expectedRevision":{"type":"integer","minimum":1},"action":{"type":"string","enum":["claim","release","complete","reopen","edit","assign","delete"]},"subject":{"type":"string"},"description":{"type":"string"},"blockedBy":{"type":"array","items":{"type":"string"}},"writeScopes":{"type":"array","items":{"type":"string"}},"owner":{"type":"string"}},"required":["id","expectedRevision","action"],"additionalProperties":false}`),
		},
	)
}

func (t teamTools) NeedsApproval(call domain.ModelToolCall) bool {
	if _, ok := teamToolGroups[call.Name]; ok {
		return false
	}
	return t.base.NeedsApproval(call)
}

func (t teamTools) Execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	if _, ok := teamToolGroups[call.Name]; !ok {
		return t.base.Execute(ctx, call)
	}
	if t.boards == nil {
		return "", errors.New("team task board is unavailable")
	}
	switch call.Name {
	case "team_task_create":
		var in nativecore.TeamCreateInput
		if err := decodeStrictJSON(call.Arguments, &in); err != nil {
			return "", errors.New("invalid team_task_create arguments")
		}
		view, err := t.boards.Create(ctx, t.session, in)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(view)
		return string(raw), err
	case "team_task_list":
		var filter nativecore.TeamListFilter
		if len(bytes.TrimSpace(call.Arguments)) > 0 {
			if err := decodeStrictJSON(call.Arguments, &filter); err != nil {
				return "", errors.New("invalid team_task_list arguments")
			}
		}
		list, err := t.boards.List(ctx, t.session, filter)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(map[string]any{"tasks": list})
		return string(raw), err
	case "team_task_get":
		var in struct {
			ID domain.TeamTaskID `json:"id"`
		}
		if err := decodeStrictJSON(call.Arguments, &in); err != nil {
			return "", errors.New("invalid team_task_get arguments")
		}
		view, err := t.boards.Get(ctx, t.session, in.ID)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(view)
		return string(raw), err
	case "team_task_update":
		var in nativecore.TeamUpdateInput
		if err := decodeStrictJSON(call.Arguments, &in); err != nil {
			return "", errors.New("invalid team_task_update arguments")
		}
		view, err := t.boards.Update(ctx, t.session, in)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(view)
		return string(raw), err
	}
	return "", errors.New("unknown team task tool")
}

// TeamProvider supplies the shared team task board tools (team group).
type TeamProvider struct {
	Factory *Factory
}

func (TeamProvider) Name() string { return "team" }

func (p TeamProvider) Build(_ context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
	if p.Factory == nil || p.Factory.TeamBoards == nil || build.Request.SessionID == "" {
		return emptyBinding{}, nil
	}
	tools := teamTools{
		base:    noBaseTools{},
		boards:  p.Factory.TeamBoards,
		session: build.Request.SessionID,
	}
	return extensions.LegacyBinding(tools, teamToolGroups, nil), nil
}

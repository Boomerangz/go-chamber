package native

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/knowledge"
	"github.com/igorzygin/go-chamber/internal/domain"
)

const projectKnowledgeTool = "project_knowledge"

type knowledgeTools struct {
	app.NativeTools
	knowledge *knowledge.ProjectKnowledge
	folder    string
	session   domain.SessionID
}

type knowledgeInput struct {
	Action    string                  `json:"action"`
	ID        string                  `json:"id"`
	Kind      domain.ProjectEntryKind `json:"kind"`
	Query     string                  `json:"query"`
	Title     *string                 `json:"title"`
	Body      *string                 `json:"body"`
	Done      *bool                   `json:"done"`
	PlanID    *string                 `json:"planId"`
	DependsOn *[]string               `json:"dependsOn"`
	Ready     bool                    `json:"ready"`
	Session   *domain.SessionID       `json:"sessionId"`
	Revision  int64                   `json:"revision"`
}

func (t knowledgeTools) Definitions() []domain.ModelTool {
	return append(t.NativeTools.Definitions(), domain.ModelTool{
		Name:        projectKnowledgeTool,
		Description: "List, read, create or update project notes, todos and Markdown plans. List returns up to 30 summaries filtered by kind, query or planId. With ready=true it returns only unfinished todos with completed prerequisites. Use get for the body and latest revision before edits. Link a note or todo with planId; dependsOn names todos in the same plan. Use link_session with an existing plan ID and revision to link a Native session in the project. Omit sessionId to use your current session or pass an empty value to clear the link.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["list","get","create","update","link_session"]},"id":{"type":"string"},"kind":{"type":"string","enum":["note","todo","plan"]},"query":{"type":"string"},"title":{"type":"string"},"body":{"type":"string"},"done":{"type":"boolean"},"planId":{"type":"string"},"dependsOn":{"type":"array","items":{"type":"string"}},"ready":{"type":"boolean"},"sessionId":{"type":"string"},"revision":{"type":"integer","minimum":1}},"required":["action"],"additionalProperties":false}`),
	})
}

func (t knowledgeTools) NeedsApproval(call domain.ModelToolCall) bool {
	if call.Name != projectKnowledgeTool {
		return t.NativeTools.NeedsApproval(call)
	}
	var input knowledgeInput
	return json.Unmarshal(call.Arguments, &input) == nil && (input.Action == "create" || input.Action == "update" || input.Action == "link_session")
}

func (t knowledgeTools) Execute(ctx context.Context, call domain.ModelToolCall) (string, error) {
	if call.Name != projectKnowledgeTool {
		return t.NativeTools.Execute(ctx, call)
	}
	var input knowledgeInput
	decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || !json.Valid(call.Arguments) {
		return "", errors.New("invalid project knowledge arguments")
	}
	if input.Session != nil && input.Action != "link_session" {
		return "", errors.New("sessionId applies to link_session")
	}
	scope, err := t.knowledge.Resolve(ctx, t.folder)
	if err != nil {
		return "", err
	}
	switch input.Action {
	case "list":
		return knowledgeJSON(t.summaries(ctx, scope, input))
	case "get":
		return knowledgeJSON(t.knowledge.Get(ctx, scope, input.ID))
	case "create":
		return knowledgeJSON(t.knowledge.Save(ctx, scope, input.apply(domain.ProjectEntry{Kind: input.Kind}), true))
	case "update":
		entry, err := t.knowledge.Get(ctx, scope, input.ID)
		if err != nil {
			return "", err
		}
		entry.Revision = input.Revision
		return knowledgeJSON(t.knowledge.Save(ctx, scope, input.apply(entry), true))
	case "link_session":
		if input.Title != nil || input.Body != nil || input.Done != nil || input.PlanID != nil || input.DependsOn != nil {
			return "", errors.New("save plan edits with update before changing the session link")
		}
		session := t.session
		if input.Session != nil {
			session = *input.Session
		}
		return knowledgeJSON(t.knowledge.LinkPlanSession(ctx, scope, input.ID, input.Revision, session))
	default:
		return "", errors.New("unknown project knowledge action")
	}
}

func (input knowledgeInput) apply(entry domain.ProjectEntry) domain.ProjectEntry {
	if input.Title != nil {
		entry.Title = *input.Title
	}
	if input.Body != nil {
		entry.Body = *input.Body
	}
	if input.Done != nil {
		entry.Done = *input.Done
	}
	entry.SetLinks(input.PlanID, input.DependsOn)
	return entry
}

type knowledgeSummary struct {
	ID        string                  `json:"id"`
	Kind      domain.ProjectEntryKind `json:"kind"`
	Title     string                  `json:"title"`
	Done      bool                    `json:"done,omitempty"`
	PlanID    string                  `json:"planId,omitempty"`
	DependsOn []string                `json:"dependsOn,omitempty"`
	Blocked   bool                    `json:"blocked,omitempty"`
	Session   domain.SessionID        `json:"sessionId,omitempty"`
	Revision  int64                   `json:"revision"`
}

func (t knowledgeTools) summaries(ctx context.Context, scope knowledge.ProjectKnowledgeScope, input knowledgeInput) ([]knowledgeSummary, error) {
	entries, err := t.knowledge.List(ctx, scope)
	if err != nil {
		return nil, err
	}
	out := []knowledgeSummary{}
	query := strings.ToLower(strings.TrimSpace(input.Query))
	for _, entry := range entries {
		if input.Kind != "" && input.Kind != entry.Kind {
			continue
		}
		if input.Ready && (entry.Kind != domain.ProjectTodo || entry.Done || entry.Blocked) {
			continue
		}
		if input.PlanID != nil && entry.PlanID != *input.PlanID &&
			(entry.Kind != domain.ProjectPlan || entry.ID != *input.PlanID) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(entry.Title+"\n"+entry.Body), query) {
			continue
		}
		out = append(out, knowledgeSummary{
			ID: entry.ID, Kind: entry.Kind, Title: entry.Title, Done: entry.Done, Revision: entry.Revision,
			PlanID: entry.PlanID, DependsOn: entry.DependsOn, Blocked: entry.Blocked, Session: entry.SessionID,
		})
		if len(out) == 30 {
			break
		}
	}
	return out, nil
}

func knowledgeJSON(value any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(value)
	return string(raw), err
}

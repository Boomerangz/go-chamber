package native

import (
	"context"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	agentToolGroups = map[string]string{
		"spawn_agent": "agents", "list_models": "agents", "wait_agent": "agents",
		"send_agent": "agents", "stop_agent": "agents",
	}
	knowledgeToolGroups = map[string]string{projectKnowledgeTool: "knowledge"}
)

type emptyBinding struct{}

func (emptyBinding) Tools() []app.Tool { return nil }

type noBaseTools struct{}

func (noBaseTools) Definitions() []domain.ModelTool         { return nil }
func (noBaseTools) NeedsApproval(domain.ModelToolCall) bool { return false }
func (noBaseTools) Execute(context.Context, domain.ModelToolCall) (string, error) {
	return "", errors.New("unknown tool")
}

// TasksProvider supplies the subagent tools (agents group).
type TasksProvider struct {
	Factory *Factory
}

func (TasksProvider) Name() string { return "agents" }

func (p TasksProvider) Build(_ context.Context, build app.ToolBuild) (app.ToolBinding, error) {
	meta := build.Conversation
	parent := domain.Conversation{
		ID: meta.ID, Parent: meta.Parent, Depth: meta.Depth, Background: meta.Background,
		Model: meta.Model, Effort: meta.Effort, PermissionMode: meta.PermissionMode,
	}
	tasks := &taskTools{
		base: noBaseTools{}, factory: p.Factory, parent: parent,
		session: build.Request.SessionID, emit: build.Emit,
	}
	return app.LegacyBinding(tasks, agentToolGroups, nil), nil
}

// KnowledgeProvider supplies project_knowledge (knowledge group) when a
// project root is available for the session.
type KnowledgeProvider struct {
	Factory *Factory
}

func (KnowledgeProvider) Name() string { return "knowledge" }

func (p KnowledgeProvider) Build(_ context.Context, build app.ToolBuild) (app.ToolBinding, error) {
	if p.Factory == nil || p.Factory.ProjectKnowledge == nil || build.Request.ChatWorkspace != "" {
		return emptyBinding{}, nil
	}
	folder := build.Request.Cwd
	if build.Request.WorktreeRepo != "" {
		folder = build.Request.WorktreeRepo
	}
	tools := knowledgeTools{
		NativeTools: noBaseTools{}, knowledge: p.Factory.ProjectKnowledge,
		folder: folder, session: build.Request.SessionID,
	}
	return app.LegacyBinding(tools, knowledgeToolGroups, nil), nil
}

// RegisterProviders registers knowledge then agents so tool order matches
// the legacy wrapping order (workspace, MCP, knowledge, agents).
func (f *Factory) RegisterProviders(registry *app.ToolRegistry) error {
	if registry == nil {
		return errors.New("tool registry is nil")
	}
	if err := registry.RegisterProvider(KnowledgeProvider{Factory: f}); err != nil {
		return err
	}
	return registry.RegisterProvider(TasksProvider{Factory: f})
}

package native

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

var (
	agentToolGroups = map[string]string{
		"spawn_agent": "agents", "list_agents": "agents", "list_models": "agents", "wait_agent": "agents",
		"send_agent": "agents", "stop_agent": "agents",
	}
	knowledgeToolGroups = map[string]string{projectKnowledgeTool: "knowledge"}
	sessionToolGroups   = map[string]string{
		"session_search":       "sessions",
		"session_read":         "sessions",
		"session_send_message": "sessions",
	}
	officeToolGroups = map[string]string{
		"document_convert":     "files",
		"document_recalculate": "files",
	}
)

type emptyBinding struct{}

func (emptyBinding) Tools() []extensions.Tool { return nil }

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

func (p TasksProvider) Build(_ context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
	meta := build.Conversation
	parent := domain.Conversation{
		ID: meta.ID, Parent: meta.Parent, Depth: meta.Depth, Background: meta.Background,
		Model: meta.Model, Effort: meta.Effort, PermissionMode: meta.PermissionMode,
	}
	tasks := &taskTools{
		base: noBaseTools{}, factory: p.Factory, parent: parent,
		session: build.Request.SessionID, emit: build.Emit,
	}
	return extensions.LegacyBinding(tasks, agentToolGroups, nil), nil
}

// KnowledgeProvider supplies project_knowledge (knowledge group) when a
// project root is available for the session.
type KnowledgeProvider struct {
	Factory *Factory
}

func (KnowledgeProvider) Name() string { return "knowledge" }

func (p KnowledgeProvider) Build(_ context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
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
	return extensions.LegacyBinding(tools, knowledgeToolGroups, nil), nil
}

// SessionsProvider supplies cross-session search, read, and messaging tools.
type SessionsProvider struct {
	Factory *Factory
}

func (SessionsProvider) Name() string { return "sessions" }

func (p SessionsProvider) Build(_ context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
	if p.Factory == nil || (p.Factory.SessionSearch == nil && (p.Factory.SessionPages == nil || p.Factory.SessionLastSeq == nil) && p.Factory.SessionMessages == nil) {
		return emptyBinding{}, nil
	}
	tools := &sessionTools{
		base:     noBaseTools{},
		session:  build.Request.SessionID,
		search:   p.Factory.SessionSearch,
		sessions: p.Factory.SessionReader,
		pages:    p.Factory.SessionPages,
		lastSeq:  p.Factory.SessionLastSeq,
		messages: p.Factory.SessionMessages,
	}
	return extensions.LegacyBinding(tools, sessionToolGroups, nil), nil
}

// OfficeProvider supplies LibreOffice document conversion/recalculation tools.
type OfficeProvider struct {
	Factory *Factory
}

func (OfficeProvider) Name() string { return "office" }

func (p OfficeProvider) Build(_ context.Context, build extensions.ToolBuild) (extensions.ToolBinding, error) {
	if p.Factory == nil || p.Factory.OfficeDocuments == nil || !p.Factory.OfficeDocuments.Available() {
		return emptyBinding{}, nil
	}
	roots := []string{build.Request.Cwd}
	if p.Factory.OfficeDir != "" {
		roots = append(roots, filepath.Join(p.Factory.OfficeDir, string(build.Request.SessionID)))
	}
	tools := &officeTools{
		base:    noBaseTools{},
		session: build.Request.SessionID,
		roots:   roots,
		office:  p.Factory.OfficeDocuments,
	}
	return extensions.LegacyBinding(tools, officeToolGroups, nil), nil
}

// RegisterProviders registers knowledge, agents, sessions, and office providers
// so tool order matches the legacy wrapping order and preserves registry
// capabilities (image results, timeouts, preset filtering).
func (f *Factory) RegisterProviders(registry *extensions.ToolRegistry) error {
	if registry == nil {
		return errors.New("tool registry is nil")
	}
	if err := registry.RegisterProvider(KnowledgeProvider{Factory: f}); err != nil {
		return err
	}
	if err := registry.RegisterProvider(TasksProvider{Factory: f}); err != nil {
		return err
	}
	if err := registry.RegisterProvider(TeamProvider{Factory: f}); err != nil {
		return err
	}
	if err := registry.RegisterProvider(SessionsProvider{Factory: f}); err != nil {
		return err
	}
	return registry.RegisterProvider(OfficeProvider{Factory: f})
}

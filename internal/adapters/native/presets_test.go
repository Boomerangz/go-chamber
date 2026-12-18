package native

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/igorzygin/go-chamber/internal/adapters/hooks"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type testPresetRepo struct {
	mu    sync.Mutex
	items map[string]map[string]domain.AgentPreset
}

func newTestPresetRepo() *testPresetRepo {
	return &testPresetRepo{items: map[string]map[string]domain.AgentPreset{}}
}

func (r *testPresetRepo) ListAgentPresets(_ context.Context, project string) ([]domain.AgentPreset, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.AgentPreset
	for _, preset := range r.items[project] {
		out = append(out, preset)
	}
	slices.SortFunc(out, func(a, b domain.AgentPreset) int { return strings.Compare(string(a.ID), string(b.ID)) })
	return out, nil
}

func (r *testPresetRepo) SaveAgentPreset(_ context.Context, project string, preset domain.AgentPreset) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items[project] == nil {
		r.items[project] = map[string]domain.AgentPreset{}
	}
	r.items[project][string(preset.ID)] = preset
	return nil
}

func (r *testPresetRepo) DeleteAgentPreset(_ context.Context, project, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[project][id]; !ok {
		return app.ErrPresetNotFound
	}
	delete(r.items[project], id)
	return nil
}

type presetToolProvider struct {
	name  string
	tools []extensions.Tool
}

func (p presetToolProvider) Name() string { return p.name }
func (p presetToolProvider) Build(context.Context, extensions.ToolBuild) (extensions.ToolBinding, error) {
	return presetBinding(p.tools), nil
}

type presetBinding []extensions.Tool

func (b presetBinding) Tools() []extensions.Tool { return b }

func presetTool(name, group string, exec func(context.Context, domain.ModelToolCall) (string, error)) extensions.Tool {
	return extensions.Tool{
		Spec:          domain.ModelTool{Name: name, Description: name, Parameters: json.RawMessage(`{"type":"object"}`)},
		Group:         group,
		NeedsApproval: func(domain.ModelToolCall) bool { return group != "files" },
		Execute:       exec,
	}
}

type scriptedModel struct {
	mu       sync.Mutex
	requests []domain.ModelRequest
	steps    int
}

func (m *scriptedModel) ListModels(context.Context) ([]app.ModelInfo, error) {
	return []app.ModelInfo{{ID: "fresh", Name: "Fresh"}}, nil
}

func (m *scriptedModel) Stream(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, req)
	m.steps++
	if m.steps == 1 {
		return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", ToolCalls: []domain.ModelToolCall{{
			ID: "call-1", Name: "write", Arguments: json.RawMessage(`{"path":"a"}`),
		}}}}, nil
	}
	if m.steps == 2 {
		return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "done"}}, nil
	}
	return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "hello"}}, nil
}

func presetFactory(t *testing.T, registry *extensions.ToolRegistry, service *extensions.AgentPresets, model *scriptedModel) *Factory {
	t.Helper()
	commands := extensions.NewCommandRegistry()
	if service != nil {
		service.WithCommands(commands)
	}
	f := &Factory{
		Repo: &memory{values: map[string]domain.Conversation{}},
		Providers: map[string]Provider{
			"codex": {Client: model, Catalog: model},
		},
		Extensions: &extensions.Extensions{
			Tools: registry, Hooks: extensions.NewHookRunner(), Commands: commands, Presets: service,
		},
		Instructions: func(string) (string, error) { return "WORKSPACE", nil },
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestNativeFactoryAppliesPresetInstructionsToolsAndCommands(t *testing.T) {
	registry := extensions.NewToolRegistry()
	writeCalls := 0
	_ = registry.RegisterProvider(presetToolProvider{name: "workspace", tools: []extensions.Tool{
		presetTool("read", "files", func(context.Context, domain.ModelToolCall) (string, error) { return "read", nil }),
		presetTool("write", "files", func(context.Context, domain.ModelToolCall) (string, error) {
			writeCalls++
			return "written", nil
		}),
		presetTool("bash", "shell", func(context.Context, domain.ModelToolCall) (string, error) { return "bash", nil }),
	}})
	repo := newTestPresetRepo()
	service := extensions.NewAgentPresets(repo, nil, func(context.Context, string) (string, error) { return "", app.ErrNotRepository }, registry).
		WithHooks(extensions.NewHookRunner())
	preset := domain.AgentPreset{
		ID: "custom", Name: "Custom", Agent: domain.AgentNative, Instructions: "PERSONA RULE",
		ToolSets: []string{"read-only"}, ExcludeTools: []string{"read"},
		Commands: []domain.PresetCommand{{Name: "expand", Description: "Expand", Prompt: "expand $ARGUMENTS"}},
	}
	if err := service.Save(context.Background(), "", t.TempDir(), "personal", preset); err != nil {
		t.Fatal(err)
	}
	model := &scriptedModel{}
	f := presetFactory(t, registry, service, model)
	ctx := context.Background()
	cwd := t.TempDir()
	runtime, err := f.Start(ctx, app.StartRequest{SessionID: "s", Agent: domain.AgentNative, Cwd: cwd, PresetID: "custom", PermissionMode: "full-access"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Send(ctx, "t1", "hello"); err != nil {
		t.Fatal(err)
	}
	endTurn(t, runtime)
	model.mu.Lock()
	req := model.requests[len(model.requests)-1]
	model.mu.Unlock()
	if !strings.Contains(req.Instructions, "PERSONA RULE") {
		t.Fatalf("persona missing: %q", req.Instructions)
	}
	base := strings.Index(req.Instructions, "You are a coding assistant")
	persona := strings.Index(req.Instructions, "PERSONA RULE")
	workspace := strings.Index(req.Instructions, "WORKSPACE")
	hint := strings.Index(req.Instructions, "Use update_plan")
	if base < 0 || !(base < persona && persona < workspace && workspace < hint) {
		t.Fatalf("instructions order wrong: %q", req.Instructions)
	}
	if strings.Contains(req.Instructions, "Delegate with spawn_agent") {
		t.Fatalf("agents hint shown while agents are disabled: %q", req.Instructions)
	}
	var names []string
	for _, tool := range req.Tools {
		names = append(names, tool.Name)
	}
	for _, disallowed := range []string{"read", "write", "bash"} {
		if slices.Contains(names, disallowed) {
			t.Fatalf("tool %q should be disabled: %v", disallowed, names)
		}
	}
	if !slices.Contains(names, "update_plan") || !slices.Contains(names, "ask_user") {
		t.Fatalf("runtime tools missing: %v", names)
	}
	if err := runtime.Send(ctx, "t2", "/expand alpha beta"); err != nil {
		t.Fatal(err)
	}
	endTurn(t, runtime)
	model.mu.Lock()
	second := model.requests[len(model.requests)-1]
	model.mu.Unlock()
	lastMessage := second.Messages[len(second.Messages)-1]
	if lastMessage.Role != "user" || lastMessage.Text != "expand alpha beta" {
		t.Fatalf("preset command prompt = %+v", lastMessage)
	}
	if writeCalls != 0 {
		t.Fatalf("disabled write called %d times", writeCalls)
	}
}

func TestNativeFactoryDeletedPresetFailsClosed(t *testing.T) {
	registry := extensions.NewToolRegistry()
	repo := newTestPresetRepo()
	service := extensions.NewAgentPresets(repo, nil, func(context.Context, string) (string, error) { return "", app.ErrNotRepository }, registry)
	ctx := context.Background()
	preset := domain.AgentPreset{ID: "custom", Name: "Custom", Agent: domain.AgentNative, ToolSets: []string{"default"}}
	if err := service.Save(ctx, "", t.TempDir(), "personal", preset); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(ctx, "", t.TempDir(), "personal", "custom"); err != nil {
		t.Fatal(err)
	}
	f := presetFactory(t, registry, service, &scriptedModel{})
	_, err := f.Start(ctx, app.StartRequest{SessionID: "s", Agent: domain.AgentNative, Cwd: t.TempDir(), PresetID: "custom"})
	if !errors.Is(err, app.ErrPresetNotFound) {
		t.Fatalf("deleted preset err = %v", err)
	}
}

func TestNativeFactoryRunsPresetCommandHook(t *testing.T) {
	registry := extensions.NewToolRegistry()
	writeCalls := 0
	_ = registry.RegisterProvider(presetToolProvider{name: "workspace", tools: []extensions.Tool{
		presetTool("write", "files", func(context.Context, domain.ModelToolCall) (string, error) {
			writeCalls++
			return "written", nil
		}),
	}})
	scriptDir := t.TempDir()
	script := filepath.Join(scriptDir, "deny.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\nprintf '%s' '{\"decision\":\"deny\",\"reason\":\"hook says no\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo := newTestPresetRepo()
	service := extensions.NewAgentPresets(repo, nil, func(context.Context, string) (string, error) { return "", app.ErrNotRepository }, registry).
		WithHooks(extensions.NewHookRunner()).WithHookFactory(hooks.New)
	preset := domain.AgentPreset{
		ID: "guarded", Name: "Guarded", Agent: domain.AgentNative, ToolSets: []string{"default"},
		Hooks: []domain.PresetHook{{Name: "deny-write", Event: domain.HookToolBefore, Command: script, TimeoutSeconds: 5}},
	}
	if err := service.Save(context.Background(), "", t.TempDir(), "personal", preset); err != nil {
		t.Fatal(err)
	}
	model := &scriptedModel{}
	f := presetFactory(t, registry, service, model)
	ctx := context.Background()
	runtime, err := f.Start(ctx, app.StartRequest{SessionID: "s", Agent: domain.AgentNative, Cwd: t.TempDir(), PresetID: "guarded", PermissionMode: "full-access"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Send(ctx, "t1", "write a file"); err != nil {
		t.Fatal(err)
	}
	endTurn(t, runtime)
	if writeCalls != 0 {
		t.Fatalf("denied write executed %d times", writeCalls)
	}
	saved, err := f.Repo.LoadConversation(ctx, runtime.NativeID())
	if err != nil {
		t.Fatal(err)
	}
	var toolResult string
	for _, message := range saved.Messages {
		if message.Role == "tool" {
			toolResult = message.Text
		}
	}
	if !strings.Contains(toolResult, "hook says no") {
		t.Fatalf("tool result = %q", toolResult)
	}
}

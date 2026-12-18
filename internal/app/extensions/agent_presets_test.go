package extensions

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type memoryPresetRepo struct {
	mu    sync.Mutex
	items map[string]map[string]domain.AgentPreset
}

func newMemoryPresetRepo() *memoryPresetRepo {
	return &memoryPresetRepo{items: map[string]map[string]domain.AgentPreset{}}
}

func (r *memoryPresetRepo) ListAgentPresets(_ context.Context, project string) ([]domain.AgentPreset, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	byID := r.items[project]
	out := make([]domain.AgentPreset, 0, len(byID))
	// deterministic order
	var ids []string
	for id := range byID {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		out = append(out, clonePreset(byID[id]))
	}
	return out, nil
}

func (r *memoryPresetRepo) SaveAgentPreset(_ context.Context, project string, preset domain.AgentPreset) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items[project] == nil {
		r.items[project] = map[string]domain.AgentPreset{}
	}
	r.items[project][string(preset.ID)] = clonePreset(preset)
	return nil
}

func (r *memoryPresetRepo) DeleteAgentPreset(_ context.Context, project, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[project][id]; !ok {
		return ErrPresetNotFound
	}
	delete(r.items[project], id)
	return nil
}

type presetLookup map[domain.SessionID]domain.SessionSnapshot

func (p presetLookup) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	snap, ok := p[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return snap, nil
}

func (p presetLookup) List(context.Context) ([]domain.SessionSnapshot, error) {
	out := make([]domain.SessionSnapshot, 0, len(p))
	for _, snap := range p {
		out = append(out, snap)
	}
	return out, nil
}

func (p presetLookup) Save(context.Context, domain.SessionSnapshot) error { return nil }

func TestAgentPresetsListBuiltinsValidateAndReserveBuiltinIDs(t *testing.T) {
	repo := newMemoryPresetRepo()
	registry := NewToolRegistry()
	service := NewAgentPresets(repo, presetLookup{"s": {ID: "s", Agent: domain.AgentNative, Cwd: "/repo"}}, func(_ context.Context, dir string) (string, error) {
		return dir, nil
	}, registry)
	ctx := context.Background()
	list, err := service.List(ctx, "s", "")
	if err != nil {
		t.Fatal(err)
	}
	if list.Project != "/repo" || len(list.Presets) != 2 {
		t.Fatalf("list = %+v", list)
	}
	if list.Presets[0].ID != "default" || !list.Presets[0].BuiltIn || list.Presets[0].Scope != "builtin" ||
		list.Presets[1].ID != "reviewer" || len(list.Presets[1].ToolSets) != 1 || list.Presets[1].ToolSets[0] != "read-only" {
		t.Fatalf("builtins = %+v", list.Presets)
	}
	valid := domain.AgentPreset{ID: "custom", Name: "Custom", Agent: domain.AgentNative, ToolSets: []string{"read-only"}}
	if err := service.Save(ctx, "s", "", "personal", valid); err != nil {
		t.Fatal(err)
	}
	if err := service.Save(ctx, "s", "", "project", valid); err != nil {
		t.Fatal(err)
	}
	badToolSet := valid
	badToolSet.ToolSets = []string{"missing"}
	if err := service.Save(ctx, "s", "", "personal", badToolSet); !errors.Is(err, ErrInvalidAgentPreset) {
		t.Fatalf("unknown tool set err = %v", err)
	}
	builtin := domain.AgentPreset{ID: "reviewer", Name: "Mine", Agent: domain.AgentNative}
	if err := service.Save(ctx, "s", "", "personal", builtin); !errors.Is(err, ErrInvalidAgentPreset) {
		t.Fatalf("builtin overwrite err = %v", err)
	}
	if err := service.Save(ctx, "s", "", "other", valid); !errors.Is(err, ErrInvalidAgentPreset) {
		t.Fatalf("bad scope err = %v", err)
	}
	if err := service.Save(ctx, "", "", "project", valid); !errors.Is(err, ErrInvalidAgentPreset) {
		t.Fatalf("project without location err = %v", err)
	}
	if err := service.Delete(ctx, "s", "", "personal", "reviewer"); !errors.Is(err, ErrInvalidAgentPreset) {
		t.Fatalf("delete builtin err = %v", err)
	}
	if err := service.Delete(ctx, "s", "", "personal", "custom"); err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(ctx, "s", "", "personal", "custom"); !errors.Is(err, ErrPresetNotFound) {
		t.Fatalf("delete missing err = %v", err)
	}
}

func TestAgentPresetsResolvePriorityAndFailClosed(t *testing.T) {
	repo := newMemoryPresetRepo()
	registry := NewToolRegistry()
	service := NewAgentPresets(repo, presetLookup{}, func(_ context.Context, dir string) (string, error) {
		if strings.HasPrefix(dir, "/repo") {
			return "/repo", nil
		}
		return "", app.ErrNotRepository
	}, registry)
	ctx := context.Background()
	personal := domain.AgentPreset{ID: "custom", Name: "Personal", Agent: domain.AgentNative, Instructions: "personal", ToolSets: []string{"coding"}}
	project := domain.AgentPreset{ID: "custom", Name: "Project", Agent: domain.AgentNative, Instructions: "project", ToolSets: []string{"read-only"}}
	if err := service.Save(ctx, "", "/repo/sub", "personal", personal); err != nil {
		t.Fatal(err)
	}
	if err := service.Save(ctx, "", "/repo/sub", "project", project); err != nil {
		t.Fatal(err)
	}
	snap := domain.SessionSnapshot{ID: "s", Agent: domain.AgentNative, Cwd: "/repo/sub"}
	got, err := service.ResolveFor(ctx, snap, "custom")
	if err != nil || got.Instructions != "project" {
		t.Fatalf("project priority = %+v, %v", got, err)
	}
	got, err = service.ResolveAt(ctx, "/elsewhere", "custom")
	if err != nil || got.Instructions != "personal" {
		t.Fatalf("personal fallback = %+v, %v", got, err)
	}
	// Standalone chats have no project scope.
	chat := snap
	chat.ChatWorkspace = "chat"
	got, err = service.ResolveFor(ctx, chat, "custom")
	if err != nil || got.Instructions != "personal" {
		t.Fatalf("chat resolution = %+v, %v", got, err)
	}
	if _, err := service.ResolveFor(ctx, snap, "missing"); !errors.Is(err, ErrPresetNotFound) {
		t.Fatalf("missing preset err = %v", err)
	}
	if _, err := service.ResolveFor(ctx, snap, "reviewer"); err != nil {
		t.Fatalf("builtin reviewer failed: %v", err)
	}
	if _, err := service.ResolveFor(ctx, snap, ""); err != nil {
		t.Fatalf("empty preset = %v", err)
	}
	// A stored preset that no longer validates fails closed.
	corrupt := domain.AgentPreset{ID: "broken", Name: "Broken", Agent: domain.AgentNative, ToolSets: []string{"gone"}}
	_ = repo.SaveAgentPreset(ctx, "", corrupt)
	if _, err := service.ResolveFor(ctx, snap, "broken"); !errors.Is(err, ErrInvalidPreset) {
		t.Fatalf("corrupt preset err = %v", err)
	}
}

func TestAgentPresetsProfileBuildsHooksCommandsAndSelection(t *testing.T) {
	repo := newMemoryPresetRepo()
	registry := NewToolRegistry()
	globalHooks := NewHookRunner(Hook{Name: "global", Order: 0})
	globalCommands := NewCommandRegistry()
	_ = globalCommands.RegisterCommand(CommandRegistration{Command: app.Command{Name: "host"}, Handler: func(context.Context, CommandInput) (CommandResult, error) {
		return CommandResult{}, nil
	}})
	var built []string
	factory := func(ph domain.PresetHook) Hook {
		built = append(built, ph.Name)
		return Hook{Name: ph.Name}
	}
	service := NewAgentPresets(repo, presetLookup{}, func(_ context.Context, dir string) (string, error) {
		if strings.HasPrefix(dir, "/repo") {
			return "/repo", nil
		}
		return "", app.ErrNotRepository
	}, registry).WithHooks(globalHooks).WithCommands(globalCommands).WithHookFactory(factory)
	preset := domain.AgentPreset{
		ID: "custom", Name: "Custom", Agent: domain.AgentNative, Instructions: "persona",
		ToolSets: []string{"read-only"}, ExcludeTools: []string{"update_plan"},
		Commands: []domain.PresetCommand{{Name: "explain", Prompt: "Explain $ARGUMENTS"}},
		Hooks: []domain.PresetHook{
			{Name: "one", Event: domain.HookTurnBefore, Command: "/bin/echo"},
			{Name: "two", Event: domain.HookToolBefore, Command: "/bin/echo", TimeoutSeconds: 5},
		},
	}
	if err := service.Save(context.Background(), "", "/repo", "personal", preset); err != nil {
		t.Fatal(err)
	}
	profile, err := service.Profile(context.Background(), domain.SessionSnapshot{ID: "s", Agent: domain.AgentNative, Cwd: "/repo"}, "custom")
	if err != nil {
		t.Fatal(err)
	}
	if profile.Preset.ID != "custom" || profile.Instructions != "persona" || !strings.Contains(profile.Instructions, "persona") {
		t.Fatalf("profile = %+v", profile)
	}
	if !slices.Equal(built, []string{"one", "two"}) {
		t.Fatalf("hook factory order = %v", built)
	}
	if profile.ToolPolicy.Allows("update_plan") {
		t.Fatal("excluded update_plan still allowed")
	}
	if profile.ToolPolicy.Allows("ask_user") != true {
		t.Fatal("ask_user should be allowed in read-only set")
	}
	if profile.Selection.Allows("agents", "spawn_agent") {
		t.Fatal("agents allowed by read-only set")
	}
	if _, ok := profile.Commands.Lookup("explain"); !ok {
		t.Fatal("preset command missing")
	}
	if _, ok := profile.Commands.Lookup("host"); !ok {
		t.Fatal("global command missing")
	}
	// Global runner remained only the global hook.
	if got := globalHooks.snapshot(); len(got) != 1 || got[0].Name != "global" {
		t.Fatalf("global runner changed: %+v", got)
	}
	if got := profile.Hooks.snapshot(); len(got) != 3 || got[0].Name != "global" || got[1].Name != "one" || got[2].Name != "two" {
		t.Fatalf("profile hooks = %+v", got)
	}
}

func TestAgentPresetsSaveRequiresValidCommandsAndHooks(t *testing.T) {
	service := NewAgentPresets(newMemoryPresetRepo(), nil, nil, NewToolRegistry())
	base := domain.AgentPreset{ID: "custom", Name: "Custom", Agent: domain.AgentNative, ToolSets: []string{"default"}}
	cases := []domain.AgentPreset{
		func() domain.AgentPreset { p := base; p.ID = "Bad"; return p }(),
		func() domain.AgentPreset { p := base; p.Agent = domain.AgentClaude; return p }(),
		func() domain.AgentPreset {
			p := base
			p.Commands = []domain.PresetCommand{{Name: "goal", Prompt: "x"}}
			return p
		}(),
		func() domain.AgentPreset {
			p := base
			p.Hooks = []domain.PresetHook{{Event: "bad", Command: "/bin/echo"}}
			return p
		}(),
	}
	for _, preset := range cases {
		if err := service.Save(context.Background(), "", "", "personal", preset); !errors.Is(err, ErrInvalidAgentPreset) {
			t.Fatalf("Save(%+v) = %v", preset, err)
		}
	}
	// A changing project root is invoked via context.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	slow := NewAgentPresets(newMemoryPresetRepo(), nil, func(context.Context, string) (string, error) {
		return "", context.Canceled
	}, NewToolRegistry())
	if _, err := slow.List(ctx, "", "/repo"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled project root err = %v", err)
	}
}

func TestAgentPresetsCanonicalizesProjectPath(t *testing.T) {
	repo := newMemoryPresetRepo()
	service := NewAgentPresets(repo, nil, func(context.Context, string) (string, error) {
		return "", app.ErrNotRepository
	}, NewToolRegistry()).WithPathResolver(func(path string) (string, error) {
		if path == "/link" {
			return "/real", nil
		}
		return path, nil
	})
	ctx := context.Background()
	preset := domain.AgentPreset{ID: "custom", Name: "Custom", Agent: domain.AgentNative, ToolSets: []string{"default"}}
	if err := service.Save(ctx, "", "/link", "project", preset); err != nil {
		t.Fatal(err)
	}
	list, err := service.List(ctx, "", "/real")
	if err != nil || list.Project != "/real" || !slices.ContainsFunc(list.Presets, func(entry AgentPresetEntry) bool {
		return entry.ID == "custom" && entry.Scope == "project"
	}) {
		t.Fatalf("canonical project list = %+v, %v", list, err)
	}
	got, err := service.ResolveAt(ctx, "/link", "custom")
	if err != nil || got.ID != "custom" {
		t.Fatalf("resolve via symlink = %+v, %v", got, err)
	}
}

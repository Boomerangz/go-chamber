package nativecore

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type memCompactionRepo struct {
	data map[string]domain.NativeCompactionOverride
}

func (m *memCompactionRepo) LoadNativeCompaction(_ context.Context, project string) (*domain.NativeCompactionOverride, error) {
	ov, ok := m.data[project]
	if !ok {
		return nil, nil
	}
	return ov.Clone(), nil
}

func (m *memCompactionRepo) SaveNativeCompaction(_ context.Context, project string, ov domain.NativeCompactionOverride) error {
	if m.data == nil {
		m.data = map[string]domain.NativeCompactionOverride{}
	}
	m.data[project] = *ov.Clone()
	return nil
}

func (m *memCompactionRepo) DeleteNativeCompaction(_ context.Context, project string) error {
	delete(m.data, project)
	return nil
}

type memHooksRepo struct {
	data map[string]map[string]domain.NativeHook
}

func (m *memHooksRepo) ListNativeHooks(_ context.Context, project string) ([]domain.NativeHook, error) {
	var out []domain.NativeHook
	for _, h := range m.data[project] {
		out = append(out, h)
	}
	return out, nil
}

func (m *memHooksRepo) SaveNativeHook(_ context.Context, project string, hook domain.NativeHook) error {
	if m.data == nil {
		m.data = map[string]map[string]domain.NativeHook{}
	}
	if m.data[project] == nil {
		m.data[project] = map[string]domain.NativeHook{}
	}
	m.data[project][hook.ID] = hook
	return nil
}

func (m *memHooksRepo) DeleteNativeHook(_ context.Context, project, id string) error {
	delete(m.data[project], id)
	return nil
}

type memSessionOverridesRepo struct {
	data map[domain.SessionID]domain.NativeSessionOverrides
}

func (m *memSessionOverridesRepo) LoadNativeSessionOverrides(_ context.Context, id domain.SessionID) (domain.NativeSessionOverrides, error) {
	ov, ok := m.data[id]
	if !ok {
		return domain.NativeSessionOverrides{}, nil
	}
	return ov.Clone(), nil
}

func (m *memSessionOverridesRepo) SaveNativeSessionOverrides(_ context.Context, id domain.SessionID, ov domain.NativeSessionOverrides) error {
	if m.data == nil {
		m.data = map[domain.SessionID]domain.NativeSessionOverrides{}
	}
	m.data[id] = ov.Clone()
	return nil
}

func (m *memSessionOverridesRepo) DeleteNativeSessionOverrides(_ context.Context, id domain.SessionID) error {
	delete(m.data, id)
	return nil
}

type stubSkillLister struct {
	skills []extensions.Skill
}

func (s stubSkillLister) ListSkillsForProject(_ context.Context, _, _ string) ([]extensions.Skill, error) {
	return s.skills, nil
}

func TestNativeCompactionSettingsPersonalAndProjectLayering(t *testing.T) {
	ctx := context.Background()
	sessions := newFakeSessions(domain.SessionSnapshot{ID: "s1", Agent: domain.AgentNative, Cwd: "/repo/sub"})
	changed := 0
	svc := NewNativeCompactionSettings(&memCompactionRepo{}, sessions, func(_ context.Context, _ string) (string, error) {
		return "/repo", nil
	}).WithOnChange(func(domain.SessionID) { changed++ })

	view, err := svc.Get(ctx, "s1", "")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if view.Effective != domain.DefaultNativeCompactionConfig() || view.Project != "/repo" {
		t.Fatalf("initial view = %+v", view)
	}

	pct75 := 75
	clearOff := false
	view, err = svc.Save(ctx, "s1", "", "personal", domain.NativeCompactionOverride{
		ThresholdPercent: &pct75,
		ClearToolOutputs: &clearOff,
	})
	if err != nil {
		t.Fatalf("Save personal: %v", err)
	}
	if view.Effective.ThresholdPercent != 75 || view.Effective.ClearToolOutputs || !view.Effective.Enabled {
		t.Fatalf("personal effective = %+v", view.Effective)
	}

	autoOff := false
	view, err = svc.Save(ctx, "s1", "", "project", domain.NativeCompactionOverride{
		Enabled: &autoOff,
	})
	if err != nil {
		t.Fatalf("Save project: %v", err)
	}
	if view.Effective.Enabled || view.Effective.ThresholdPercent != 75 || view.Override == nil {
		t.Fatalf("project effective = %+v, override = %+v", view.Effective, view.Override)
	}
	if changed != 2 {
		t.Fatalf("onChange count = %d, want 2", changed)
	}

	// Clearing project override restores personal settings.
	view, err = svc.Save(ctx, "s1", "", "project", domain.NativeCompactionOverride{})
	if err != nil {
		t.Fatalf("Clear project: %v", err)
	}
	if !view.Effective.Enabled || view.Override != nil {
		t.Fatalf("after clear view = %+v", view)
	}
}

func TestNativeHooksSettingsPersonalProjectMergeAndValidation(t *testing.T) {
	ctx := context.Background()
	sessions := newFakeSessions(domain.SessionSnapshot{ID: "s1", Agent: domain.AgentNative, Cwd: "/repo"})
	svc := NewNativeHooksSettings(&memHooksRepo{}, sessions, func(_ context.Context, d string) (string, error) {
		return d, nil
	})

	_, err := svc.Save(ctx, "s1", "", "personal", domain.NativeHook{
		ID: "lint", Name: "Personal Lint", Event: domain.HookToolBefore, Command: "/bin/true", Tools: []string{"bash"}, Enabled: true,
	})
	if err != nil {
		t.Fatalf("Save personal lint: %v", err)
	}
	_, err = svc.Save(ctx, "s1", "", "personal", domain.NativeHook{
		ID: "audit", Name: "Audit", Event: domain.HookTurnAfter, Command: "/bin/true", Enabled: false,
	})
	if err != nil {
		t.Fatalf("Save personal audit: %v", err)
	}
	_, err = svc.Save(ctx, "s1", "", "project", domain.NativeHook{
		ID: "lint", Name: "Project Lint", Event: domain.HookToolBefore, Command: "/bin/echo", Tools: []string{"edit"}, Enabled: false,
	})
	if err != nil {
		t.Fatalf("Save project lint override: %v", err)
	}

	eff, err := svc.Effective(ctx, "s1", "")
	if err != nil {
		t.Fatalf("Effective: %v", err)
	}
	if len(eff) != 2 {
		t.Fatalf("Effective len = %d (%+v), want 2", len(eff), eff)
	}
	if eff[0].ID != "audit" || eff[0].Scope != "personal" {
		t.Fatalf("eff[0] = %+v", eff[0])
	}
	if eff[1].ID != "lint" || eff[1].Scope != "project" || eff[1].Name != "Project Lint" || eff[1].Enabled {
		t.Fatalf("eff[1] = %+v", eff[1])
	}

	if _, err := svc.Delete(ctx, "s1", "", "project", "lint"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	eff, _ = svc.Effective(ctx, "s1", "")
	if len(eff) != 2 || eff[1].Scope != "personal" || !eff[1].Enabled {
		t.Fatalf("after delete eff = %+v", eff)
	}
}

func TestNativeSessionSettingsResolveUpdateResetCopyAndMCPOverride(t *testing.T) {
	ctx := context.Background()
	sessions := newFakeSessions(
		domain.SessionSnapshot{ID: "s1", Agent: domain.AgentNative, Cwd: "/repo"},
		domain.SessionSnapshot{ID: "s2", Agent: domain.AgentNative, Cwd: "/repo"},
		domain.SessionSnapshot{ID: "c1", Agent: domain.AgentClaude, Cwd: "/repo"},
	)
	overridesRepo := &memSessionOverridesRepo{}
	compSvc := NewNativeCompactionSettings(&memCompactionRepo{}, sessions, func(_ context.Context, d string) (string, error) { return d, nil })
	hooksSvc := NewNativeHooksSettings(&memHooksRepo{}, sessions, func(_ context.Context, d string) (string, error) { return d, nil })
	_, _ = hooksSvc.Save(ctx, "s1", "", "personal", domain.NativeHook{
		ID: "guard", Name: "Guard", Event: domain.HookToolBefore, Command: "/bin/true", Enabled: true,
	})
	_, _ = hooksSvc.Save(ctx, "s1", "", "personal", domain.NativeHook{
		ID: "opt", Name: "Opt", Event: domain.HookTurnAfter, Command: "/bin/true", Enabled: false,
	})

	mcpRepo := &settingsTestMCPRepo{}
	mcpSvc := NewNativeMCPSettings(mcpRepo, sessions, func(_ context.Context, d string) (string, error) { return d, nil }, []domain.MCPConnection{
		{Name: "startup_srv", Command: "/bin/true"},
	}).WithSessionOverrides(overridesRepo)
	_ = mcpSvc.Save(ctx, "s1", "personal", NativeMCPEntry{
		MCPConnection: domain.MCPConnection{Name: "github", URL: "https://mcp.example.com"},
		Enabled:       false,
	})

	var reloaded []domain.SessionID
	sessSvc := NewNativeSessionSettings(NativeSessionSettingsConfig{
		Repo:        overridesRepo,
		Sessions:    sessions,
		ProjectRoot: func(_ context.Context, d string) (string, error) { return d, nil },
		Compaction:  compSvc,
		Hooks:       hooksSvc,
		MCP:         mcpSvc,
		Skills: stubSkillLister{skills: []extensions.Skill{
			{Name: "deploy", Scope: "project", Source: "agents", Enabled: true},
			{Name: "legacy", Scope: "user", Source: "claude", Enabled: false},
		}},
		OnChange: func(id domain.SessionID) { reloaded = append(reloaded, id) },
	})

	// Non-native session rejected.
	if _, err := sessSvc.Resolve(ctx, "c1"); !errors.Is(err, ErrNativeSessionSettingsUnsupported) {
		t.Fatalf("non-native Resolve err = %v", err)
	}

	pct85 := 85
	off := false
	view, err := sessSvc.Update(ctx, "s1", domain.NativeSessionOverrides{
		Compaction: &domain.NativeCompactionOverride{Enabled: &off, ThresholdPercent: &pct85},
		Skills:     map[string]bool{"deploy": false, "legacy": true},
		MCP:        map[string]bool{"startup_srv": false, "github": true},
		Hooks:      map[string]bool{"hook:guard": false, "hook:opt": true},
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if !view.HasOverrides || view.Compaction.Effective.Enabled || view.Compaction.Effective.ThresholdPercent != 85 {
		t.Fatalf("compaction view = %+v", view.Compaction)
	}
	if len(reloaded) != 1 || reloaded[0] != "s1" {
		t.Fatalf("reloaded = %v", reloaded)
	}

	// MCP Effective honors session overrides (disabling startup_srv and enabling github).
	effMCP, err := mcpSvc.Effective(ctx, "s1")
	if err != nil {
		t.Fatalf("mcp Effective: %v", err)
	}
	if len(effMCP) != 1 || effMCP[0].Name != "github" {
		t.Fatalf("effMCP = %+v, want [github]", effMCP)
	}

	// EffectiveCommandHooks honors session overrides (disabling guard and enabling opt).
	effHooks, err := sessSvc.EffectiveCommandHooks(ctx, "s1", "/repo", domain.AgentPreset{})
	if err != nil {
		t.Fatalf("EffectiveCommandHooks: %v", err)
	}
	if len(effHooks) != 1 || effHooks[0].ID != "opt" {
		t.Fatalf("effHooks = %+v, want [opt]", effHooks)
	}

	// Copy to s2 (Fork/Subagent inheritance).
	if err := sessSvc.Copy(ctx, "s1", "s2"); err != nil {
		t.Fatalf("Copy: %v", err)
	}
	s2View, err := sessSvc.Resolve(ctx, "s2")
	if err != nil {
		t.Fatalf("Resolve s2: %v", err)
	}
	if !s2View.HasOverrides || s2View.Compaction.Effective.ThresholdPercent != 85 {
		t.Fatalf("copied s2View = %+v", s2View)
	}

	// Reset s1 clears all overrides.
	resetView, err := sessSvc.Reset(ctx, "s1")
	if err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if resetView.HasOverrides || !resetView.Compaction.Effective.Enabled || resetView.Compaction.Effective.ThresholdPercent != 60 {
		t.Fatalf("resetView = %+v", resetView)
	}
}

func TestNativeRuntimeRespectsCompactionConfig(t *testing.T) {
	ctx := context.Background()
	bigText := strings.Repeat("word ", 600) // ~750 tokens
	mkRuntime := func(cfg domain.NativeCompactionConfig) *NativeRuntime {
		return NewNativeRuntime(NativeRuntimeConfig{
			SessionID:     "s1",
			ContextWindow: 1000,
			Conversation: domain.Conversation{
				ID:    "c1",
				Model: "p:m",
				Messages: []domain.ModelMessage{
					{Role: "user", Text: bigText},
					{Role: "assistant", Text: "ok", ToolCalls: []domain.ModelToolCall{{ID: "tc1", Name: "bash"}}},
					{Role: "tool", CallID: "tc1", Text: strings.Repeat("out ", 400)},
					{Role: "user", Text: "next"},
				},
			},
			Repo: &fakeConvRepo{},
			LoadCompactionConfig: func(context.Context) (domain.NativeCompactionConfig, error) {
				return cfg, nil
			},
		})
	}

	// 1. Disabled auto-compact: needsCompaction is false even above 60%.
	rtDisabled := mkRuntime(domain.NativeCompactionConfig{Enabled: false, ThresholdPercent: 60, ClearToolOutputs: false})
	if rtDisabled.needsCompaction(ctx) {
		t.Fatal("needsCompaction should be false when Enabled=false")
	}
	if err := rtDisabled.clearOldToolOutputs(ctx); err != nil {
		t.Fatalf("clearOldToolOutputs: %v", err)
	}
	if rtDisabled.cfg.Conversation.Messages[2].Cleared {
		t.Fatal("tool output should not be cleared when ClearToolOutputs=false")
	}

	// 2. High threshold (95%): small context below threshold does not compact.
	rtHigh := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:     "s1",
		ContextWindow: 2000,
		Conversation: domain.Conversation{
			ID:       "c1",
			Model:    "p:m",
			Messages: []domain.ModelMessage{{Role: "user", Text: strings.Repeat("x", 5600)}}, // ~1400 tokens = 70%
		},
		LoadCompactionConfig: func(context.Context) (domain.NativeCompactionConfig, error) {
			return domain.NativeCompactionConfig{Enabled: true, ThresholdPercent: 85, ClearToolOutputs: true}, nil
		},
	})
	if rtHigh.needsCompaction(ctx) {
		t.Fatal("70% context should not compact at 85% threshold")
	}

	// 3. Lower threshold (60%): 70% context DOES need compaction.
	rtLow := NewNativeRuntime(NativeRuntimeConfig{
		SessionID:     "s1",
		ContextWindow: 2000,
		Conversation: domain.Conversation{
			ID:       "c1",
			Model:    "p:m",
			Messages: []domain.ModelMessage{{Role: "user", Text: strings.Repeat("x", 5600)}}, // ~1400 tokens = 70%
		},
		LoadCompactionConfig: func(context.Context) (domain.NativeCompactionConfig, error) {
			return domain.NativeCompactionConfig{Enabled: true, ThresholdPercent: 60, ClearToolOutputs: true}, nil
		},
	})
	if !rtLow.needsCompaction(ctx) {
		t.Fatal("70% context should compact at 60% threshold")
	}
}

func TestNativeGoalMaxAutoTurnsRuntimeAndSessionOverride(t *testing.T) {
	ctx := context.Background()
	sessions := newFakeSessions(domain.SessionSnapshot{ID: "s1", Agent: domain.AgentNative, Cwd: "/repo"})
	rtSettings := NewNativeRuntimeSettings(&memRuntimeSettingsRepo{})
	if err := rtSettings.SetGoalMaxAutoTurns(ctx, 35); err != nil {
		t.Fatalf("SetGoalMaxAutoTurns(35): %v", err)
	}
	if err := rtSettings.SetGoalMaxAutoTurns(ctx, 201); !errors.Is(err, ErrNativeGoalMaxAutoTurns) {
		t.Fatalf("SetGoalMaxAutoTurns(201) err = %v", err)
	}
	ovRepo := &memSessionOverridesRepo{}
	sessSvc := NewNativeSessionSettings(NativeSessionSettingsConfig{
		Repo:     ovRepo,
		Sessions: sessions,
		Runtime:  rtSettings,
	})
	if got, err := sessSvc.EffectiveGoalMaxAutoTurns(ctx, "s1"); err != nil || got != 35 {
		t.Fatalf("default EffectiveGoalMaxAutoTurns = (%d, %v), want 35", got, err)
	}
	cap3 := 3
	view, err := sessSvc.Update(ctx, "s1", domain.NativeSessionOverrides{GoalMaxAutoTurns: &cap3})
	if err != nil {
		t.Fatalf("Update GoalMaxAutoTurns: %v", err)
	}
	if !view.HasOverrides || view.GoalMaxAutoTurns.Default != 35 || view.GoalMaxAutoTurns.Effective != 3 || view.GoalMaxAutoTurns.Override == nil || *view.GoalMaxAutoTurns.Override != 3 {
		t.Fatalf("GoalMaxAutoTurns view = %+v", view.GoalMaxAutoTurns)
	}
	if got, err := sessSvc.EffectiveGoalMaxAutoTurns(ctx, "s1"); err != nil || got != 3 {
		t.Fatalf("overridden EffectiveGoalMaxAutoTurns = (%d, %v), want 3", got, err)
	}

	// Verify Goal.ContinueWithLimit stops at custom cap=3 instead of 20.
	g, err := domain.NewGoal("ship feature")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if !g.ContinueWithLimit(3) {
			t.Fatalf("ContinueWithLimit(3) stopped early at %d", i)
		}
	}
	if g.ContinueWithLimit(3) {
		t.Fatal("ContinueWithLimit(3) should pause at 3")
	}
	if g.Status != domain.GoalPaused || !strings.Contains(g.ProgressWithLimit(3), "continuation 3 of 3") {
		t.Fatalf("goal progress = %q, status = %s", g.ProgressWithLimit(3), g.Status)
	}
}

type fakeSessions struct {
	snaps map[domain.SessionID]domain.SessionSnapshot
}

func newFakeSessions(list ...domain.SessionSnapshot) *fakeSessions {
	m := map[domain.SessionID]domain.SessionSnapshot{}
	for _, s := range list {
		m[s.ID] = s
	}
	return &fakeSessions{snaps: m}
}

func (f *fakeSessions) Save(context.Context, domain.SessionSnapshot) error { return nil }
func (f *fakeSessions) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f.snaps[id]
	if !ok {
		return domain.SessionSnapshot{}, errors.New("not found")
	}
	return s, nil
}
func (f *fakeSessions) List(context.Context) ([]domain.SessionSnapshot, error) { return nil, nil }

type settingsTestMCPRepo struct {
	data map[string]map[string]NativeMCPEntry
}

func (m *settingsTestMCPRepo) ListNativeMCP(_ context.Context, project string) ([]NativeMCPEntry, error) {
	var out []NativeMCPEntry
	for _, e := range m.data[project] {
		out = append(out, e)
	}
	return out, nil
}
func (m *settingsTestMCPRepo) SaveNativeMCP(_ context.Context, project string, e NativeMCPEntry) error {
	if m.data == nil {
		m.data = map[string]map[string]NativeMCPEntry{}
	}
	if m.data[project] == nil {
		m.data[project] = map[string]NativeMCPEntry{}
	}
	m.data[project][e.Name] = e
	return nil
}
func (m *settingsTestMCPRepo) DeleteNativeMCP(_ context.Context, project, name string) error {
	delete(m.data[project], name)
	return nil
}

type fakeConvRepo struct{}

func (fakeConvRepo) SaveConversation(context.Context, domain.Conversation) error { return nil }
func (fakeConvRepo) LoadConversation(context.Context, string) (domain.Conversation, error) {
	return domain.Conversation{}, nil
}

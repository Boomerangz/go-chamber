package extensions

import (
	"context"
	"errors"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func presetTestManager(t *testing.T) (*app.Manager, *memRepo, *fakeFactory, *AgentPresets) {
	t.Helper()
	repo := newMemRepo()
	factory := &fakeFactory{}
	registry := NewToolRegistry()
	service := NewAgentPresets(newMemoryPresetRepo(), repo, func(_ context.Context, dir string) (string, error) {
		if dir == "/tmp/proj" || dir == "/repo" || len(dir) > 6 && dir[:6] == "/repo/" {
			return "/repo", nil
		}
		return "", app.ErrNotRepository
	}, registry)
	m := app.NewManager(app.ManagerConfig{Repo: repo, Bus: nopBus{}, Runtimes: factory, Presets: service})
	t.Cleanup(m.Close)
	return m, repo, factory, service
}

func TestCreateSessionWithPresetValidatesBeforeCreating(t *testing.T) {
	m, repo, _, service := presetTestManager(t)
	ctx := context.Background()
	if _, err := m.CreateSessionWithPreset(ctx, domain.AgentNative, "/tmp/proj", "missing"); !errors.Is(err, ErrPresetNotFound) {
		t.Fatalf("unknown preset err = %v", err)
	}
	if len(repo.items) != 0 {
		t.Fatalf("session created for invalid preset: %+v", repo.items)
	}
	if _, err := m.CreateSessionWithPreset(ctx, domain.AgentClaude, "/tmp/proj", "reviewer"); !errors.Is(err, ErrPresetUnsupported) {
		t.Fatalf("non-native preset err = %v", err)
	}
	if len(repo.items) != 0 {
		t.Fatalf("non-native session created: %+v", repo.items)
	}
	snap, err := m.CreateSessionWithPreset(ctx, domain.AgentNative, "/tmp/proj", "reviewer")
	if err != nil || snap.Preset != "reviewer" {
		t.Fatalf("create = %+v, %v", snap, err)
	}
	if stored, _ := repo.Get(ctx, snap.ID); stored.Preset != "reviewer" {
		t.Fatalf("stored = %+v", stored)
	}

	custom := domain.AgentPreset{ID: "custom", Name: "Custom", Agent: domain.AgentNative, ToolSets: []string{"read-only"}}
	if err := service.Save(ctx, "", "/repo/sub", "project", custom); err != nil {
		t.Fatal(err)
	}
	projectSnap, err := m.CreateSessionWithPreset(ctx, domain.AgentNative, "/tmp/proj", "custom")
	if err != nil || projectSnap.Preset != "custom" {
		t.Fatalf("project preset create = %+v, %v", projectSnap, err)
	}
}

func TestManagerSetPresetRetiresIdleRuntimeAndRestartsNextTurn(t *testing.T) {
	m, repo, factory, _ := presetTestManager(t)
	ctx := context.Background()
	snap, err := m.CreateSession(ctx, domain.AgentNative, "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	first := newFakeRuntime("n1")
	startWith(t, m, factory, snap.ID, first)
	endTurn(t, m, first, snap.ID)

	got, err := m.SetPreset(ctx, snap.ID, "reviewer")
	if err != nil || got.Preset != "reviewer" {
		t.Fatalf("SetPreset = %+v, %v", got, err)
	}
	if stored, _ := repo.Get(ctx, snap.ID); stored.Preset != "reviewer" {
		t.Fatalf("stored = %+v", stored)
	}
	eventually(t, "idle runtime retired", first.isClosed)

	second := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{second}
	if err := m.SendMessage(ctx, snap.ID, "again"); err != nil {
		t.Fatal(err)
	}
	reqs := factory.requests()
	last := reqs[len(reqs)-1]
	if last.PresetID != "reviewer" || last.Preset.ID != "reviewer" || last.NativeID != "n1" {
		t.Fatalf("restart request = %+v", last)
	}
}

func TestManagerSetPresetDuringRunningAppliesNextTurn(t *testing.T) {
	m, _, factory, _ := presetTestManager(t)
	ctx := context.Background()
	snap, err := m.CreateSession(ctx, domain.AgentNative, "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	first := newFakeRuntime("n1")
	startWith(t, m, factory, snap.ID, first)
	got, err := m.SetPreset(ctx, snap.ID, "reviewer")
	if err != nil || got.Preset != "reviewer" {
		t.Fatalf("SetPreset = %+v, %v", got, err)
	}
	if first.isClosed() {
		t.Fatal("active runtime was closed during a running turn")
	}
	endTurn(t, m, first, snap.ID)
	second := newFakeRuntime("n1")
	factory.runtimes = []*fakeRuntime{second}
	if err := m.SendMessage(ctx, snap.ID, "next"); err != nil {
		t.Fatal(err)
	}
	reqs := factory.requests()
	last := reqs[len(reqs)-1]
	if last.PresetID != "reviewer" || last.Preset.ID != "reviewer" || len(reqs) != 2 {
		t.Fatalf("next turn request = %+v (%d requests)", last, len(reqs))
	}
}

func TestManagerPresetErrorsForkAndChildInheritance(t *testing.T) {
	m, _, factory, _ := presetTestManager(t)
	ctx := context.Background()
	claude, err := m.CreateSession(ctx, domain.AgentClaude, "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetPreset(ctx, claude.ID, "reviewer"); !errors.Is(err, ErrPresetUnsupported) {
		t.Fatalf("non-native SetPreset err = %v", err)
	}

	parent, err := m.CreateSessionWithPreset(ctx, domain.AgentNative, "/tmp/proj", "reviewer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetPreset(ctx, parent.ID, "missing"); !errors.Is(err, ErrPresetNotFound) {
		t.Fatalf("unknown SetPreset err = %v", err)
	}
	if got, _ := m.GetSession(ctx, parent.ID); got.Preset != "reviewer" {
		t.Fatalf("preset changed on failed switch: %+v", got)
	}
	// Attach and finish a turn so the parent has a native id to fork.
	parentRuntime := newFakeRuntime("n1")
	startWith(t, m, factory, parent.ID, parentRuntime)
	endTurn(t, m, parentRuntime, parent.ID)
	forkRuntime := newFakeRuntime("n2")
	factory.next = forkRuntime
	fork, err := m.Fork(ctx, parent.ID)
	if err != nil || fork.Preset != "reviewer" {
		t.Fatalf("fork = %+v, %v", fork, err)
	}
	forkReq := factory.requests()[len(factory.requests())-1]
	if forkReq.PresetID != "reviewer" || forkReq.Preset.ID != "reviewer" {
		t.Fatalf("fork start request = %+v", forkReq)
	}

	// Native child sessions inherit the parent preset.
	child := newFakeRuntime("child-thread")
	factory.next = child
	childSnap, err := m.StartNativeChild(ctx, parent.ID, app.NativeChildRequest{ThreadID: "child-thread", Model: "codex:fresh", PermissionMode: "read-only"}, nil)
	if err != nil || childSnap.Preset != "reviewer" {
		t.Fatalf("child = %+v, %v", childSnap, err)
	}
	childReq := factory.requests()[len(factory.requests())-1]
	if childReq.PresetID != "reviewer" || childReq.Preset.ID != "reviewer" {
		t.Fatalf("child start request = %+v", childReq)
	}
}

func TestManagerStartFailsClosedForDeletedPreset(t *testing.T) {
	m, _, factory, service := presetTestManager(t)
	ctx := context.Background()
	if err := service.Save(ctx, "", "", "personal", domain.AgentPreset{
		ID: "custom", Name: "Custom", Agent: domain.AgentNative, ToolSets: []string{"default"},
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := m.CreateSessionWithPreset(ctx, domain.AgentNative, "/tmp/proj", "custom")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(ctx, "", "", "personal", "custom"); err != nil {
		t.Fatal(err)
	}
	factory.runtimes = []*fakeRuntime{newFakeRuntime("n1")}
	err = m.SendMessage(ctx, snap.ID, "hi")
	if !errors.Is(err, ErrPresetNotFound) {
		t.Fatalf("deleted preset Start err = %v", err)
	}
	if len(factory.requests()) != 0 {
		t.Fatalf("factory started with deleted preset: %+v", factory.requests())
	}
}

package nativecore

import (
	"context"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeModelSettingsRepo struct {
	profiles map[string]NativeModelProfile
	defaults map[string]NativeModelDefault
}

func (f *fakeModelSettingsRepo) ListProfiles(context.Context) ([]NativeModelProfile, error) {
	var out []NativeModelProfile
	for _, p := range f.profiles {
		out = append(out, p)
	}
	return out, nil
}
func (f *fakeModelSettingsRepo) SaveProfile(_ context.Context, p NativeModelProfile) error {
	f.profiles[p.ID] = p
	return nil
}
func (f *fakeModelSettingsRepo) DeleteProfile(_ context.Context, id string) error {
	delete(f.profiles, id)
	return nil
}
func (f *fakeModelSettingsRepo) GetDefault(_ context.Context, project string) (NativeModelDefault, error) {
	return f.defaults[project], nil
}
func (f *fakeModelSettingsRepo) SetDefault(_ context.Context, d NativeModelDefault) error {
	f.defaults[d.Project] = d
	return nil
}
func (f *fakeModelSettingsRepo) DeleteDefault(_ context.Context, project string) error {
	delete(f.defaults, project)
	return nil
}

type fakeModelCatalog struct {
	models []app.ModelInfo
}

func (f *fakeModelCatalog) Models(context.Context, domain.AgentKind) ([]app.ModelInfo, error) {
	return f.models, nil
}

func TestNativeModelSettingsProfilesAndPriorityFallback(t *testing.T) {
	repo := &fakeModelSettingsRepo{
		profiles: map[string]NativeModelProfile{},
		defaults: map[string]NativeModelDefault{},
	}
	cat := &fakeModelCatalog{
		models: []app.ModelInfo{
			{ID: "openrouter:first", Efforts: []string{"low", "high"}},
			{ID: "codex:gpt-5", Efforts: []string{"medium", "high"}},
		},
	}
	svc := NewNativeModelSettings(repo, cat, nil)

	if _, err := svc.SaveProfile(context.Background(), NativeModelProfile{
		ID: "fast", Name: "Fast", Model: "openrouter:first", Effort: "low", StepLimit: 50, Preferred: true,
	}); err != nil {
		t.Fatalf("SaveProfile: %v", err)
	}

	// Set personal default and removed-model project default -> falls back to personal default!
	if _, err := svc.SetDefault(context.Background(), "personal", "", NativeModelDefault{
		Model: "codex:gpt-5", Effort: "high", StepLimit: 120,
	}); err != nil {
		t.Fatalf("SetDefault personal: %v", err)
	}
	if _, err := svc.SetDefault(context.Background(), "project", "/tmp/p", NativeModelDefault{
		Model: "openrouter:removed", StepLimit: 80,
	}); err != nil {
		t.Fatalf("SetDefault project: %v", err)
	}

	res, err := svc.ResolveForNewSession(context.Background(), "/tmp/p", false, app.ResolvedNativeChoice{}, "")
	if err != nil {
		t.Fatalf("ResolveForNewSession: %v", err)
	}
	if res.Model != "codex:gpt-5" || res.Effort != "high" || res.StepLimit != 120 {
		t.Fatalf("unexpected fallback result: %+v", res)
	}

	// Profile overrides defaults.
	res2, err := svc.ResolveForNewSession(context.Background(), "/tmp/p", false, app.ResolvedNativeChoice{}, "fast")
	if err != nil || res2.Model != "openrouter:first" || res2.StepLimit != 50 {
		t.Fatalf("profile override failed: %+v err=%v", res2, err)
	}
}

type staleReplayModel struct {
	calls int
}

func (m *staleReplayModel) Stream(_ context.Context, req domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
	m.calls++
	if m.calls == 1 {
		return domain.ModelResult{}, app.ErrModelReplayStale
	}
	for _, msg := range req.Messages {
		if len(msg.Replay.Data) > 0 {
			return domain.ModelResult{}, ErrInvalidCredential
		}
	}
	return domain.ModelResult{Message: domain.ModelMessage{Role: "assistant", Text: "recovered"}}, nil
}

func TestNativeRuntimeClearsStaleReplayAndRetriesOnce(t *testing.T) {
	model := &staleReplayModel{}
	rt := NewNativeRuntime(NativeRuntimeConfig{
		Model: model,
		Conversation: domain.Conversation{
			Model: "openrouter:m",
			Messages: []domain.ModelMessage{
				{Role: "assistant", Text: "old", Replay: domain.ModelReplay{Data: []byte("stale")}},
			},
		},
	})
	res, err := rt.stream(context.Background(), domain.ModelRequest{
		Model:    "openrouter:m",
		Messages: rt.cfg.Conversation.Messages,
	}, nil)
	if err != nil || model.calls != 2 || res.Message.Text != "recovered" {
		t.Fatalf("res=%+v calls=%d err=%v", res, model.calls, err)
	}
	if len(rt.cfg.Conversation.Messages[0].Replay.Data) != 0 {
		t.Fatalf("expected Replay to be cleared on conversation message")
	}
}

type noopTools struct{}

func (noopTools) Definitions() []domain.ModelTool {
	return []domain.ModelTool{{Name: "session_send_message"}}
}
func (noopTools) NeedsApproval(domain.ModelToolCall) bool { return false }
func (noopTools) Execute(context.Context, domain.ModelToolCall) (string, error) {
	return "ok", nil
}

func TestAutoReviewBlocksSessionSendMessage(t *testing.T) {
	rt := NewNativeRuntime(NativeRuntimeConfig{
		Tools: noopTools{},
	})
	_, err := rt.executeTurnTool(context.Background(), "t1", domain.ModelToolCall{
		ID: "c1", Name: "session_send_message", Arguments: []byte(`{"session_id":"s2","message":"hi"}`),
	}, nativeTurnOptions{autoReview: true, reviewReadOnly: false})
	if err == nil || !strings.Contains(err.Error(), "auto-review") {
		t.Fatalf("expected auto-review block for session_send_message, got err=%v", err)
	}
}

func TestSessionSnapshotEqualChecksStepLimit(t *testing.T) {
	a := domain.SessionSnapshot{ID: "s1", StepLimit: 10}
	b := domain.SessionSnapshot{ID: "s1", StepLimit: 20}
	if a.Equal(b) {
		t.Fatalf("expected snapshots with different StepLimit not to be Equal")
	}
	b.StepLimit = 10
	if !a.Equal(b) {
		t.Fatalf("expected identical snapshots to be Equal")
	}
}

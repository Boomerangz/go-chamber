package review

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestWalkthroughUsesTheDiffAndDetectsContentChanges(t *testing.T) {
	m, _, _, _ := newArchiveManager(t)
	ctx := context.Background()
	session, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetModel(ctx, session.ID, "test:model", ""); err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{changes: []app.FileChange{{Path: "one.go"}, {Path: "two.go"}}}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	seen := make(chan domain.ModelRequest, 2)
	model := nativeModelFunc(func(_ context.Context, request domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		seen <- request
		return domain.ModelResult{Message: domain.ModelMessage{Text: `{"steps":[{"title":"Entry point","explanation":"Start here","hunks":[2]}]}`}}, nil
	})
	w := NewWalkthroughs(ctx, worktrees, model, nil, nil)
	if state, err := w.Start(ctx, session.ID, WalkthroughTarget{}, WalkthroughChoice{}); err != nil || state.Status != "running" {
		t.Fatalf("start: %+v %v", state, err)
	}
	eventually(t, "walkthrough ready", func() bool {
		state, err := w.Status(ctx, session.ID, WalkthroughTarget{}, WalkthroughView{}, false)
		return err == nil && state.Status == "ready"
	})
	select {
	case request := <-seen:
		if request.Model != "test:model" || len(request.Tools) != 0 || !json.Valid(request.OutputSchema) ||
			!strings.Contains(request.Instructions, " in English.") || !strings.Contains(request.Messages[0].Text, "diff two.go") {
			t.Fatalf("unexpected model input: %+v", request)
		}
	case <-time.After(time.Second):
		t.Fatal("no model request")
	}
	state, err := w.Start(ctx, session.ID, WalkthroughTarget{}, WalkthroughChoice{})
	if err != nil || state.Status != "ready" || len(state.Steps) != 1 || len(state.Uncovered) != 1 || state.Uncovered[0] != "one.go" {
		t.Fatalf("cached walkthrough: %+v %v", state, err)
	}
	select {
	case <-seen:
		t.Fatal("an identical diff caused another model call")
	default:
	}
	git.changes[0].Path = "replaced.go"
	state, err = w.Status(ctx, session.ID, WalkthroughTarget{}, WalkthroughView{}, true)
	if err != nil || !state.Stale || len(state.Steps) != 1 {
		t.Fatalf("changed diff: %+v %v", state, err)
	}
	if state.Steps[0].Outdated || len(state.UncoveredHunks) != 1 || state.UncoveredHunks[0].Path != "replaced.go" {
		t.Fatalf("uncovered change marked a retained step as outdated: %+v", state)
	}
	git.changes = nil
	state, err = w.Status(ctx, session.ID, WalkthroughTarget{}, WalkthroughView{}, true)
	if err != nil || !state.Stale || !state.Steps[0].Outdated || len(state.UncoveredHunks) != 0 {
		t.Fatalf("cleared diff: %+v %v", state, err)
	}
}

type walkthroughCatalog []app.ModelInfo

func (catalog walkthroughCatalog) Models(context.Context, domain.AgentKind) ([]app.ModelInfo, error) {
	return catalog, nil
}

func TestWalkthroughSelectsSupportedModelsAndChecksTheirWindow(t *testing.T) {
	ctx := context.Background()
	w := Walkthroughs{catalog: walkthroughCatalog{
		{ID: "chat"},
		{ID: "small", StructuredOutput: true, ContextWindow: 4096},
		{ID: "large", StructuredOutput: true, ContextWindow: 100000},
	}}
	for _, tc := range []struct {
		session, requested, want string
		size                     int
		wantErr                  error
	}{
		{session: "chat", want: "small", size: 10},
		{session: "large", want: "large", size: 10},
		{session: "large", requested: "small", want: "small", size: 10},
		{session: "large", requested: "small", size: 20000, wantErr: ErrWalkthroughSize},
		{requested: "chat", size: 10, wantErr: ErrWalkthroughModel},
		{requested: "missing", size: 10, wantErr: ErrWalkthroughModel},
	} {
		model, err := w.selectModel(ctx, domain.SessionSnapshot{Model: tc.session}, tc.requested, tc.size)
		if !errors.Is(err, tc.wantErr) || model != tc.want {
			t.Fatalf("selection %+v returned %q, %v", tc, model, err)
		}
	}
}

type testWalkthroughCache []WalkthroughRecord

func (cache testWalkthroughCache) LoadWalkthrough(_ context.Context, _ domain.SessionID, lookup WalkthroughLookup) (*WalkthroughRecord, error) {
	for _, record := range cache {
		if lookup.Scope == record.State.Scope && lookup.matches(record.State.WalkthroughChoice) &&
			(lookup.Digest == "" || lookup.Digest == record.Digest) {
			return &record, nil
		}
	}
	return nil, nil
}

func (testWalkthroughCache) SaveWalkthrough(context.Context, domain.SessionID, WalkthroughRecord) error {
	return errors.New("test cache is read-only")
}

func TestWalkthroughShowsSavedChoiceOrMarksThePreviousOne(t *testing.T) {
	ctx := context.Background()
	manager, _, _, _ := newArchiveManager(t)
	s, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	en := WalkthroughChoice{Model: "reviewer", Language: "en"}
	ru := WalkthroughChoice{Model: "reviewer", Language: "ru"}
	records := testWalkthroughCache{
		{Digest: "new", State: WalkthroughState{Status: "ready", WalkthroughChoice: en, Steps: []WalkthroughStep{{Title: "English"}}}},
		{Digest: "new", State: WalkthroughState{Status: "ready", WalkthroughChoice: ru, Steps: []WalkthroughStep{{Title: "Russian"}}}},
	}
	w := NewWalkthroughs(ctx, app.NewWorktrees(app.WorktreesConfig{Sessions: manager}), nil, nil, records)
	w.jobs[walkthroughKey{id: s.ID}] = &walkthroughJob{WalkthroughRecord: records[0]}
	for _, tc := range []struct {
		choice   WalkthroughChoice
		title    string
		previous bool
	}{
		{WalkthroughChoice{}, "English", false},
		{ru, "Russian", false},
		{WalkthroughChoice{Model: "another", Language: "ru"}, "English", true},
	} {
		state, err := w.Status(ctx, s.ID, WalkthroughTarget{}, WalkthroughView{Choice: tc.choice}, false)
		if err != nil || state.PreviousChoice != tc.previous || len(state.Steps) != 1 || state.Steps[0].Title != tc.title {
			t.Fatalf("choice %+v returned %+v, %v", tc.choice, state, err)
		}
	}
	invalid := WalkthroughChoice{Language: "unknown"}
	if _, err := w.Status(ctx, s.ID, WalkthroughTarget{}, WalkthroughView{Choice: invalid}, false); !errors.Is(err, ErrWalkthroughLang) {
		t.Fatalf("invalid lookup returned %v", err)
	}
	if _, err := w.Start(ctx, s.ID, WalkthroughTarget{}, invalid); !errors.Is(err, ErrWalkthroughLang) {
		t.Fatalf("invalid generation returned %v", err)
	}
}

func TestWalkthroughCoalescesStartsAndCanCancel(t *testing.T) {
	m, _, _, _ := newArchiveManager(t)
	ctx := context.Background()
	session, err := m.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	git := &fakeGit{changes: []app.FileChange{{Path: "one.go"}}}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: m, Git: git})
	started, done := make(chan struct{}), make(chan struct{})
	model := nativeModelFunc(func(ctx context.Context, _ domain.ModelRequest, _ func(domain.ModelDelta) error) (domain.ModelResult, error) {
		close(started)
		<-ctx.Done()
		close(done)
		return domain.ModelResult{}, ctx.Err()
	})
	w := NewWalkthroughs(ctx, worktrees, model, nil, nil)
	for range 2 {
		if state, err := w.Start(ctx, session.ID, WalkthroughTarget{}, WalkthroughChoice{}); err != nil || state.Status != "running" {
			t.Fatalf("start: %+v %v", state, err)
		}
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("model did not start")
	}
	if state, err := w.Cancel(ctx, session.ID, WalkthroughTarget{}); err != nil || state.Status != "idle" {
		t.Fatalf("cancel: %+v %v", state, err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("model was not cancelled")
	}
	git.changes = make([]app.FileChange, app.MaxChangeSnapshotFiles+1)
	if _, err := w.Start(ctx, session.ID, WalkthroughTarget{}, WalkthroughChoice{}); !errors.Is(err, ErrWalkthroughSize) {
		t.Fatalf("oversized diff: %v", err)
	}
}

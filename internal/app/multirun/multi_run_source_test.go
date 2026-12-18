package multirun

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type sourceRunHistory map[domain.Seq]app.HistoryPage

func (h sourceRunHistory) HistoryPage(_ context.Context, _ domain.SessionID, before domain.Seq, _ int) (app.HistoryPage, error) {
	return h[before], nil
}

func TestAskAnotherModelKeepsFirstSessionAndReplaysItsPrompt(t *testing.T) {
	ctx := context.Background()
	manager, _, bus, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	factory.runtimes = []*fakeRuntime{newFakeRuntime("extra")}
	prompt := &domain.Item{ID: "prompt", Kind: domain.ItemUserMessage, Text: "  Evaluate the repository\n"}
	item := domain.Event{Seq: 2, Type: domain.EventItemUpdated, Item: prompt}
	history := sourceRunHistory{
		0: {Before: 4, HasMore: true, Events: []domain.Event{item, {Seq: 6, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "original reply"}}}},
		4: {Events: []domain.Event{
			{Seq: 1, Type: domain.EventTurnStarted, Session: &domain.SessionSnapshot{Model: "test:original", Effort: "high"}},
			item,
			{Seq: 3, Type: domain.EventItemUpdated, Item: &domain.Item{Kind: domain.ItemAssistantMessage, Text: "part of the reply"}},
		}},
	}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager, additional: true}, nil, nil, history, nil)
	input := MultiRunSourceInput{Choices: []MultiRunChoice{{Model: "test:second"}}}
	if existing, err := runs.ComparisonSource(ctx, source.ID); err != nil || existing.GroupID != "" {
		t.Fatalf("eligible source = %+v, %v", existing, err)
	}
	repo.saveErr = errors.New("write failed")
	if _, err := runs.AskAnotherModel(ctx, source.ID, input); !errors.Is(err, repo.saveErr) || len(factory.requests()) != 0 {
		t.Fatalf("failed group save = %v, runtime requests = %+v", err, factory.requests())
	}
	repo.saveErr = nil
	group, err := runs.AskAnotherModel(ctx, source.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(group.Runs) != 2 || group.Runs[0].SessionID != source.ID ||
		group.Runs[0].Model != "test:original" || group.Runs[0].Effort != "high" {
		t.Fatalf("original run = %+v", group.Runs)
	}
	if existing, err := runs.AskAnotherModel(ctx, source.ID, input); err != nil || existing.ID != group.ID {
		t.Fatalf("reopened group = %+v, %v", existing, err)
	}
	if existing, err := runs.ComparisonSource(ctx, source.ID); err != nil || existing.GroupID != group.ID {
		t.Fatalf("saved comparison = %+v, %v", existing, err)
	}
	eventually(t, "additional model receives the original prompt", func() bool {
		for _, event := range bus.snapshot() {
			if event.Type == domain.EventItemUpdated && event.Item.Kind == domain.ItemUserMessage && event.Item.Text == prompt.Text {
				return event.SessionID != source.ID
			}
		}
		return false
	})
	requests := factory.requests()
	if len(requests) != 1 || requests[0].Model != "test:second" || requests[0].Cwd != "/repo" {
		t.Fatalf("runtime requests = %+v", requests)
	}
}

func TestAskAnotherModelValidatesSourceAndLaunchOptionsBeforeSaving(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	history := sourceRunHistory{0: {Events: []domain.Event{
		{Seq: 1, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "first", Kind: domain.ItemUserMessage, Text: "first"}},
		{Seq: 2, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "reply"}},
	}}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager}, nil, nil, history, nil)
	one := []MultiRunChoice{{Model: "test:working"}}
	for _, tc := range []struct {
		name  string
		input MultiRunSourceInput
	}{
		{name: "missing model"},
		{name: "over group limit", input: MultiRunSourceInput{Choices: make([]MultiRunChoice, maxRunsPerVariant)}},
		{name: "worktrees unavailable", input: MultiRunSourceInput{Isolate: true, Choices: one}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := runs.AskAnotherModel(ctx, source.ID, tc.input); !errors.Is(err, ErrInvalidMultiRun) {
				t.Fatalf("launch error = %v", err)
			}
		})
	}
	if _, err := runs.AskAnotherModel(ctx, "unknown", MultiRunSourceInput{Choices: one}); !errors.Is(err, app.ErrSessionNotFound) {
		t.Fatalf("missing source error = %v", err)
	}
	if _, err := manager.ArchiveSession(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.AskAnotherModel(ctx, source.ID, MultiRunSourceInput{Choices: one}); !errors.Is(err, ErrInvalidMultiRun) {
		t.Fatalf("archived source error = %v", err)
	}
	if len(repo.groups) != 0 || len(factory.requests()) != 0 {
		t.Fatalf("rejected launch saved groups %+v or started %+v", repo.groups, factory.requests())
	}
}

type missingSourceBase struct{ app.MultiRunGit }

func (missingSourceBase) ResolveWorktreeBase(context.Context, string, string) (string, error) {
	return "", app.ErrNoBranch
}

func TestAskAnotherModelCannotIsolateFromAMissingBranch(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	history := sourceRunHistory{0: {Events: []domain.Event{
		{Seq: 1, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "first", Kind: domain.ItemUserMessage, Text: "first"}},
		{Seq: 2, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "reply"}},
	}}}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager}, &app.Worktrees{}, missingSourceBase{}, history, nil)
	input := MultiRunSourceInput{Choices: []MultiRunChoice{{Model: "test:working"}}, Isolate: true, Branch: "missing"}
	if _, err := runs.AskAnotherModel(ctx, source.ID, input); !errors.Is(err, app.ErrNoBranch) {
		t.Fatalf("missing base error = %v", err)
	}
	if len(repo.groups) != 0 || len(factory.requests()) != 0 {
		t.Fatalf("rejected launch saved groups %+v or started %+v", repo.groups, factory.requests())
	}
}

func TestAskAnotherModelRejectsAnUnfinishedOrChangedFirstPrompt(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name        string
		result      domain.TurnResult
		steer       bool
		attachments []string
	}{
		{name: "stopped", result: domain.TurnResult{Stopped: true, Text: "partial"}},
		{name: "failed", result: domain.TurnResult{IsError: true, Text: "partial"}},
		{name: "steered", result: domain.TurnResult{Text: "reply"}, steer: true},
		{name: "attachment", result: domain.TurnResult{Text: "reply"}, attachments: []string{"image.png"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, _, _, factory := newArchiveManager(t)
			source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
			if err != nil {
				t.Fatal(err)
			}
			events := []domain.Event{{Seq: 1, Type: domain.EventItemUpdated, Item: &domain.Item{
				ID: "first", Kind: domain.ItemUserMessage, Text: "first", Images: tc.attachments,
			}}}
			if tc.steer {
				events = append(events, domain.Event{Seq: 2, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "second", Kind: domain.ItemUserMessage, Text: "clarification"}})
			}
			events = append(events, domain.Event{Seq: 3, Type: domain.EventTurnEnded, Result: &tc.result})
			repo := &multiRunMemory{groups: map[string]MultiRun{}}
			runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager}, nil, nil, sourceRunHistory{0: {Events: events}}, nil)
			_, err = runs.AskAnotherModel(ctx, source.ID, MultiRunSourceInput{Choices: []MultiRunChoice{{Model: "test:working"}}})
			if !errors.Is(err, ErrInvalidMultiRun) || len(factory.requests()) != 0 {
				t.Fatalf("ask with %s = %v, runtime requests %+v", tc.name, err, factory.requests())
			}
		})
	}
}

func TestAskAnotherModelReusesTheOriginalWorktreeBase(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/trees/original")
	if err != nil {
		t.Fatal(err)
	}
	original := &domain.Worktree{Repo: "/repo", Path: source.Cwd, Branch: "original", Base: "saved-commit"}
	if _, err = manager.SetWorktree(ctx, source.ID, original); err != nil {
		t.Fatal(err)
	}
	factory.runtimes = []*fakeRuntime{newFakeRuntime("other")}
	history := sourceRunHistory{0: {Events: []domain.Event{
		{Seq: 1, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "first", Kind: domain.ItemUserMessage, Text: "first"}},
		{Seq: 2, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "reply"}},
	}}}
	git := &fakeGit{top: "/repo"}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: manager, Git: git, Root: "/trees"})
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager}, worktrees, &multiRunGitTest{git: git}, history, nil)
	group, err := runs.AskAnotherModel(ctx, source.ID, MultiRunSourceInput{Isolate: true, Choices: []MultiRunChoice{{Model: "test:working"}}})
	if err != nil || group.Base != original.Base || group.Cwd != original.Repo {
		t.Fatalf("comparison pinned to %+v, %v", group, err)
	}
	eventually(t, "other model receives its own worktree", func() bool {
		detail, err := runs.Detail(ctx, group.ID)
		if err != nil || detail.Runs[1].Session == nil || detail.Runs[1].Status != "launched" {
			return false
		}
		other := detail.Runs[1].Session.Worktree
		return other != nil && other.Base == original.Base && other.Path != original.Path
	})
}

type racingSourceHistory struct {
	sourceRunHistory
	ready   chan<- struct{}
	release <-chan struct{}
}

func (h racingSourceHistory) HistoryPage(ctx context.Context, session domain.SessionID, before domain.Seq, limit int) (app.HistoryPage, error) {
	h.ready <- struct{}{}
	select {
	case <-h.release:
		return h.sourceRunHistory.HistoryPage(ctx, session, before, limit)
	case <-ctx.Done():
		return app.HistoryPage{}, ctx.Err()
	}
}

func TestAskAnotherModelConcurrentLaunchesShareOneGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	manager, _, _, factory := newArchiveManager(t)
	source, err := manager.CreateSession(ctx, domain.AgentNative, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	factory.runtimes = []*fakeRuntime{newFakeRuntime("extra")}
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	history := racingSourceHistory{
		sourceRunHistory: sourceRunHistory{0: {Events: []domain.Event{
			{Seq: 1, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "first", Kind: domain.ItemUserMessage, Text: "first"}},
			{Seq: 2, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "reply"}},
		}}},
		ready: ready, release: release,
	}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(context.Background(), repo, multiRunSessions{Manager: manager}, nil, nil, history, nil)
	type reply struct {
		id  string
		err error
	}
	replies := make(chan reply, 2)
	for range 2 {
		go func() {
			group, err := runs.AskAnotherModel(ctx, source.ID, MultiRunSourceInput{Choices: []MultiRunChoice{{Model: "test:working"}}})
			replies <- reply{group.ID, err}
		}()
	}
	for range 2 {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("both launch requests did not reach the history reader")
		}
	}
	close(release)
	first, second := <-replies, <-replies
	if first.err != nil || second.err != nil || first.id == "" || first.id != second.id {
		t.Fatalf("concurrent launch groups = %+v, %+v", first, second)
	}
	eventually(t, "one additional session launched", func() bool {
		group, err := repo.GetMultiRun(ctx, first.id)
		return err == nil && group.Runs[1].Status == "launched"
	})
	if requests := factory.requests(); len(requests) != 1 {
		t.Fatalf("runtime requests = %+v", requests)
	}
}

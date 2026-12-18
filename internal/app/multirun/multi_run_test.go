package multirun

import (
	"context"
	"sync"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type multiRunMemory struct {
	mu      sync.Mutex
	groups  map[string]MultiRun
	saveErr error
}

func (m *multiRunMemory) SaveMultiRun(_ context.Context, run MultiRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveErr != nil {
		return m.saveErr
	}
	run.Runs = append([]MultiRunEntry{}, run.Runs...)
	run.Fusions = append([]FusionEntry(nil), run.Fusions...)
	run.Cleanup = append([]MultiRunCleanup(nil), run.Cleanup...)
	m.groups[run.ID] = run
	return nil
}

func (m *multiRunMemory) GetMultiRun(_ context.Context, id string) (MultiRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	run, ok := m.groups[id]
	if !ok {
		return MultiRun{}, ErrMultiRunNotFound
	}
	run.Runs = append([]MultiRunEntry{}, run.Runs...)
	run.Fusions = append([]FusionEntry(nil), run.Fusions...)
	run.Cleanup = append([]MultiRunCleanup(nil), run.Cleanup...)
	return run, nil
}

func (m *multiRunMemory) ListMultiRuns(context.Context) ([]MultiRun, error) { return nil, nil }

func (m *multiRunMemory) MultiRunMembership(context.Context) (map[domain.SessionID]MultiRunMembership, error) {
	return nil, nil
}

func (m *multiRunMemory) ActiveMultiRunForSession(_ context.Context, id domain.SessionID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, group := range m.groups {
		if group.KeptSessionID != "" {
			continue
		}
		for _, member := range group.Runs {
			if member.SessionID == id {
				return group.ID, nil
			}
		}
		for _, member := range group.Fusions {
			if member.SessionID == id {
				return group.ID, nil
			}
		}
	}
	return "", nil
}

type multiRunSessions struct {
	*app.Manager
	additional bool
}

func (m multiRunSessions) Models(context.Context, domain.AgentKind) ([]app.ModelInfo, error) {
	if m.additional {
		return []app.ModelInfo{{ID: "test:first"}, {ID: "test:second"}}, nil
	}
	return []app.ModelInfo{{ID: "test:working"}}, nil
}

func TestMultiRunKeepsSuccessfulSessionsWhenOneModelDisappears(t *testing.T) {
	ctx := context.Background()
	manager, _, bus, factory := newArchiveManager(t)
	runtime := newFakeRuntime("native-working")
	factory.runtimes = []*fakeRuntime{runtime}
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager}, nil, nil, nil, nil)
	group, err := runs.Start(ctx, MultiRunInput{Name: "Evaluate", Cwd: "/repo", Prompt: "Explain the repository", Models: []string{"test:missing", "test:working"}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "both attempts recorded", func() bool {
		group, err = repo.GetMultiRun(ctx, group.ID)
		return err == nil && group.Runs[0].Error != "" && group.Runs[1].Status == "launched"
	})
	got := factory.requests()
	if group.Runs[0].SessionID != "" || group.Runs[1].SessionID == "" || len(got) != 1 || got[0].Model != "test:working" || got[0].Cwd != "/repo" {
		t.Fatalf("group %+v, started %+v", group, got)
	}
	foundPrompt, notified := false, false
	for _, event := range bus.snapshot() {
		if event.Item != nil && event.Item.Kind == domain.ItemUserMessage && event.Item.Text == "Explain the repository" {
			foundPrompt = true
		}
		if event.Type == domain.EventMultiRunMembership && event.SessionID == group.Runs[1].SessionID {
			notified = true
		}
	}
	if !foundPrompt {
		t.Fatal("the surviving session did not receive the original prompt")
	}
	if !notified {
		t.Fatal("the surviving session did not publish membership")
	}
}

type multiRunGitTest struct {
	git   *fakeGit
	bases []string
}

func (g *multiRunGitTest) ResolveWorktreeBase(_ context.Context, _, branch string) (string, error) {
	return branch + "-pinned", nil
}

func (g *multiRunGitTest) AddWorktreeAt(ctx context.Context, repo, path, branch, base string) (domain.Worktree, error) {
	g.bases = append(g.bases, base)
	wt, err := g.git.AddWorktree(ctx, repo, path, branch)
	wt.Base = base
	return wt, err
}

type multiRunHistory struct{}

func (multiRunHistory) HistoryPage(_ context.Context, id domain.SessionID, _ domain.Seq, _ int) (app.HistoryPage, error) {
	return app.HistoryPage{Events: []domain.Event{
		{Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "reply from " + string(id)}},
	}}, nil
}

func TestMultiRunPinsOneBaseAndReadsRepliesFromEachSession(t *testing.T) {
	ctx := context.Background()
	manager, _, _, factory := newArchiveManager(t)
	factory.runtimes = []*fakeRuntime{newFakeRuntime("native-first"), newFakeRuntime("native-second")}
	git := &fakeGit{top: "/repo"}
	gitBase := &multiRunGitTest{git: git}
	worktrees := app.NewWorktrees(app.WorktreesConfig{Sessions: manager, Git: git, Root: "/trees"})
	repo := &multiRunMemory{groups: map[string]MultiRun{}}
	runs := NewMultiRuns(ctx, repo, multiRunSessions{Manager: manager, additional: true}, worktrees, gitBase, multiRunHistory{}, nil)
	input := MultiRunInput{Name: "Compare", Cwd: "/repo", Prompt: "Implement it", Models: []string{"test:first", "test:second"}, Isolate: true, Branch: "main"}
	group, err := runs.Start(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "both runs ready", func() bool {
		group, err = runs.Detail(ctx, group.ID)
		return err == nil && group.Runs[0].Status == "launched" && group.Runs[1].Status == "launched"
	})
	for _, entry := range group.Runs {
		if entry.Session.Worktree == nil || entry.Session.Worktree.Base != "main-pinned" ||
			entry.Reply != "reply from "+string(entry.SessionID) {
			t.Fatalf("run %+v", entry)
		}
	}
	if len(gitBase.bases) != 2 || group.Runs[0].Session.Cwd == group.Runs[1].Session.Cwd {
		t.Fatalf("worktrees not isolated: %+v", group)
	}
	input.Models[1] = input.Models[0]
	if _, err := runs.Start(ctx, input); err == nil {
		t.Fatal("duplicate model accepted")
	}
}

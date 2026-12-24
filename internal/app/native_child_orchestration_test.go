package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeDelegationAntigravityPermissionCeiling(t *testing.T) {
	for _, tc := range []struct {
		name, parent, requested, want string
		invalid                       bool
	}{
		{"inherit full access", "full-access", "", "full-access", false},
		{"request full access", "full-access", "full-access", "full-access", false},
		{"narrow to read only", "full-access", "read-only", "plan", false},
		{"narrow to safety net", "full-access", "safety-net", "accept-edits", false},
		{"auto cannot widen", "auto", "full-access", "", true},
		{"safety net cannot widen", "safety-net", "full-access", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			repo, factory, ids := newMemRepo(), &fakeFactory{next: newFakeRuntime("agy-native")}, &counter{}
			mgr := NewManager(ManagerConfig{Repo: repo, Runtimes: factory, Bus: newFakeBus(), Eraser: repo, NewID: ids.next, Now: func() time.Time { return archiveClock }})
			t.Cleanup(mgr.Close)
			root, err := mgr.CreateSession(ctx, domain.AgentNative, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mgr.SetPermissionMode(ctx, root.ID, tc.parent); err != nil {
				t.Fatal(err)
			}
			child, err := mgr.StartNativeChild(ctx, root.ID, NativeChildRequest{Agent: domain.AgentAntigravity, Task: "review", PermissionMode: tc.requested}, nil)
			if tc.invalid {
				if !errors.Is(err, domain.ErrInvalidPermissionMode) {
					t.Fatalf("expected ceiling rejection, got %v", err)
				}
				if len(factory.requests()) != 0 {
					t.Fatal("runtime started despite ceiling rejection")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			requests := factory.requests()
			if child.PermissionMode != tc.want || len(requests) != 1 || requests[0].PermissionMode != tc.want {
				t.Fatalf("child mode %q, runtime requests %+v; want %q", child.PermissionMode, requests, tc.want)
			}
		})
	}
}

type staticCatalog map[domain.AgentKind][]ModelInfo

func (c staticCatalog) Models(_ context.Context, agent domain.AgentKind) ([]ModelInfo, error) {
	return c[agent], nil
}

func TestManagerChildAgentsExternalDelegationLifecycle(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	claudeRT := newFakeRuntime("claude-native-1")
	repo, bus, factory, ids := newMemRepo(), newFakeBus(), &fakeFactory{next: claudeRT}, &counter{}

	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Runtimes: factory,
		Bus:      bus,
		Eraser:   repo,
		NewID:    ids.next,
		Now:      func() time.Time { return archiveClock },
		Models: staticCatalog{
			domain.AgentClaude: {{ID: "claude-sonnet-4", Name: "Sonnet"}},
			domain.AgentNative: {{ID: "openrouter:m", Name: "M"}},
		},
	})
	t.Cleanup(mgr.Close)

	root, err := mgr.CreateSession(ctx, domain.AgentNative, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetPermissionMode(ctx, root.ID, "auto"); err != nil {
		t.Fatal(err)
	}

	ca := mgr.ChildAgents(nil)
	// Start external Claude child under Native root
	child, err := ca.Start(ctx, root.ID, NativeChildRequest{
		Agent:          domain.AgentClaude,
		Task:           "review code",
		Title:          "Claude reviewer",
		Model:          "claude-sonnet-4",
		PermissionMode: "read-only",
	})
	if err != nil {
		t.Fatalf("Start external child: %v", err)
	}
	if child.ParentID != root.ID || child.Agent != domain.AgentClaude || child.PermissionMode != "plan" {
		t.Fatalf("unexpected child snap: %+v", child)
	}

	// List subtree includes the Claude child
	list, err := ca.List(ctx, root.ID)
	if err != nil || len(list) != 1 || list[0].SessionID != child.ID || list[0].Agent != domain.AgentClaude {
		t.Fatalf("List = %+v, err=%v", list, err)
	}

	// Emit turn completion and wait
	go func() {
		time.Sleep(20 * time.Millisecond)
		claudeRT.events <- domain.Event{
			SessionID: child.ID,
			Type:      domain.EventTurnEnded,
			Result:    &domain.TurnResult{Text: "looks good"},
		}
	}()
	out, err := ca.Wait(ctx, root.ID, child.ID, 2*time.Second)
	if err != nil || out.Status != "completed" || !strings.Contains(out.Result, "looks good") {
		t.Fatalf("Wait = %+v, err=%v", out, err)
	}

	// Send follow-up message to idle external child
	msgStatus, err := ca.Send(ctx, root.ID, child.ID, "double check edge cases")
	if err != nil || msgStatus != "Child started" {
		t.Fatalf("Send = (%q, %v)", msgStatus, err)
	}
	if err := ca.Interrupt(ctx, root.ID, child.ID); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}

	// Unauthorized parent cannot inspect/wait/interrupt child
	other, _ := mgr.CreateSession(ctx, domain.AgentNative, cwd)
	if _, err := ca.Wait(ctx, other.ID, child.ID, time.Second); err == nil {
		t.Fatal("expected rejection for non-parent wait")
	}
	if err := ca.Interrupt(ctx, other.ID, child.ID); err == nil {
		t.Fatal("expected rejection for non-parent interrupt")
	}

	// Models query for external agent
	models, err := ca.Models(ctx, root.ID, domain.AgentClaude)
	if err != nil || len(models) != 1 || models[0].ID != "claude-sonnet-4" {
		t.Fatalf("Models = %+v, err=%v", models, err)
	}
}

type fakeEventHistory map[domain.SessionID][]domain.Event

func (h fakeEventHistory) History(session domain.SessionID, _ domain.Seq) []domain.Event {
	return h[session]
}

func (h fakeEventHistory) Requests(domain.SessionID) []domain.Event { return nil }

func TestManagerChildAgentsFallsBackToHistoryAssistantText(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	claudeRT := newFakeRuntime("claude-native-2")
	repo, bus, factory, ids := newMemRepo(), newFakeBus(), &fakeFactory{next: claudeRT}, &counter{}
	hist := fakeEventHistory{}

	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Runtimes: factory,
		Bus:      bus,
		History:  hist,
		Eraser:   repo,
		NewID:    ids.next,
		Now:      func() time.Time { return archiveClock },
	})
	t.Cleanup(mgr.Close)

	root, err := mgr.CreateSession(ctx, domain.AgentNative, cwd)
	if err != nil {
		t.Fatal(err)
	}
	ca := mgr.ChildAgents(nil)
	child, err := ca.Start(ctx, root.ID, NativeChildRequest{
		Agent: domain.AgentClaude, Task: "say hi", Title: "History child",
	})
	if err != nil {
		t.Fatal(err)
	}
	hist[child.ID] = []domain.Event{
		{SessionID: child.ID, Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", Kind: domain.ItemAssistantMessage, Text: "hello "}},
		{SessionID: child.ID, Type: domain.EventTextDelta, Delta: &domain.Delta{ItemID: "a1", Text: "from history"}},
	}
	go func() {
		time.Sleep(15 * time.Millisecond)
		// Empty TurnResult.Text triggers lastAssistantText fallback
		claudeRT.events <- domain.Event{SessionID: child.ID, Type: domain.EventTurnEnded, Result: &domain.TurnResult{}}
	}()
	out, err := ca.Wait(ctx, root.ID, child.ID, 2*time.Second)
	if err != nil || out.Result != "hello from history" {
		t.Fatalf("Wait history fallback = %+v, err=%v", out, err)
	}
}

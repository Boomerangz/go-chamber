package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type titleRepo map[domain.SessionID]domain.SessionSnapshot

func (r titleRepo) Get(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	if s, ok := r[id]; ok {
		return s, nil
	}
	return domain.SessionSnapshot{}, errors.New("not found")
}

func TestNotificationFor(t *testing.T) {
	repo := titleRepo{
		"s1":    {ID: "s1", Agent: domain.AgentClaude, Title: "Fix the build"},
		"child": {ID: "child", Agent: domain.AgentCodex, ParentID: "s1"},
		"bare":  {ID: "bare", Agent: domain.AgentCodex},
	}
	n := NewNotifications(repo)
	ctx := context.Background()
	long := strings.Repeat("x", 300)

	cases := []struct {
		name string
		ev   domain.Event
		want *Notification
	}{
		{"permission request", domain.Event{SessionID: "s1", Type: domain.EventRequestOpened,
			Request: &domain.Request{ID: "r1", Kind: domain.RequestPermission, Title: "Run command", Prompt: "ls"}},
			&Notification{Title: "Fix the build needs you", Body: "Run command", URL: "/s/s1", Tag: "request-r1"}},
		{"question uses the prompt", domain.Event{SessionID: "bare", Type: domain.EventRequestOpened,
			Request: &domain.Request{ID: "r2", Kind: domain.RequestQuestion, Prompt: "Red or blue?"}},
			&Notification{Title: "Codex session needs you", Body: "Red or blue?", URL: "/s/bare", Tag: "request-r2"}},
		{"turn done", domain.Event{SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: long}},
			&Notification{Title: "Fix the build finished", Body: long[:140] + "…", URL: "/s/s1", Tag: "turn-s1"}},
		{"turn failed", domain.Event{SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{IsError: true, Error: "boom"}},
			&Notification{Title: "Fix the build failed", Body: "boom", URL: "/s/s1", Tag: "turn-s1"}},
		{"turn cut off by the agent's exit", domain.Event{SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{InterruptionReason: domain.ExitCrashed}},
			&Notification{Title: "Fix the build was interrupted", Body: "the agent exited", URL: "/s/s1", Tag: "turn-s1"}},
		{"a restart's interrupted turns stay quiet", domain.Event{SessionID: "s1", Type: domain.EventTurnEnded, Result: &domain.TurnResult{InterruptionReason: domain.ExitServerRestart}}, nil},
		{"subagent turns stay quiet", domain.Event{SessionID: "child", Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "x"}}, nil},
		{"deltas stay quiet", domain.Event{SessionID: "s1", Type: domain.EventTextDelta}, nil},
		{"unknown session still notifies", domain.Event{SessionID: "gone", Type: domain.EventTurnEnded},
			&Notification{Title: "Session finished", Body: "", URL: "/s/gone", Tag: "turn-gone"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := n.For(ctx, c.ev)
			if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestNativeGoalNotificationsReportOnlySettlementOrFailure(t *testing.T) {
	repo := titleRepo{"s1": {ID: "s1", Agent: domain.AgentNative, Title: "Ship the change"}}
	n := NewNotifications(repo)
	ctx := context.Background()
	for _, tc := range []struct {
		goal   domain.GoalStatus
		stop   bool
		failed bool
		title  string
		tag    string
	}{
		{goal: domain.GoalActive},
		{goal: domain.GoalPaused, stop: true},
		{},
		{goal: domain.GoalComplete, title: "Ship the change: goal complete", tag: "goal-s1"},
		{goal: domain.GoalBlocked, title: "Ship the change: goal blocked", tag: "goal-s1"},
		{goal: domain.GoalBudgetLimited, title: "Ship the change: goal budget reached", tag: "goal-s1"},
		{goal: domain.GoalPaused, failed: true, title: "Ship the change failed", tag: "turn-s1"},
	} {
		ev := domain.Event{Type: domain.EventTurnEnded, SessionID: "s1", Result: &domain.TurnResult{
			Goal:    &domain.GoalTurnResult{Status: tc.goal, Objective: "The assignment", Note: "Auditor evidence"},
			Stopped: tc.stop, IsError: tc.failed, Error: "provider offline",
		}}
		got := n.For(ctx, ev)
		if tc.title == "" {
			if got != nil {
				t.Fatalf("%q unexpectedly notified %+v", tc.goal, got)
			}
		} else if got == nil || got.Title != tc.title || got.Tag != tc.tag || got.URL != "/s/s1" ||
			(tc.tag == "goal-s1" && got.Body != "Auditor evidence") {
			t.Fatalf("%q produced %+v", tc.goal, got)
		}
	}
}

func TestAutoReviewNotifiesOnlyAtSettlement(t *testing.T) {
	ctx := context.Background()
	n := NewNotifications(titleRepo{})
	for _, id := range []domain.SessionID{"implementation", "reviewer"} {
		if got := n.For(ctx, domain.Event{SessionID: id, Type: domain.EventTurnEnded, Result: &domain.TurnResult{AutoReview: true}}); got != nil {
			t.Fatalf("round completion notified %+v", got)
		}
	}
	finished := domain.Event{SessionID: "reviewer", Type: domain.EventAutoReviewFinished,
		Review: &domain.AutoReviewNotice{SourceID: "implementation", Status: "disputed"}}
	got := n.For(ctx, finished)
	if got == nil || got.Title != "Auto-review disputed" || got.URL != "/s/reviewer" || got.Tag != "review-reviewer" {
		t.Fatalf("settlement notification %+v", got)
	}
	presence := NewPresence()
	presence.Report(Look{Client: "page", Session: "implementation", Visible: true, Focused: true})
	if got := n.SkipWatched(presence).For(ctx, finished); got != nil {
		t.Fatalf("the implementation chat already shows the result: %+v", got)
	}
}

type recordPusher struct{ got []Notification }

func (p *recordPusher) Push(_ context.Context, n Notification) error {
	p.got = append(p.got, n)
	return nil
}

func TestNotificationsWatchForwardsUntilClosed(t *testing.T) {
	events := make(chan domain.Event, 3)
	events <- domain.Event{SessionID: "s1", Type: domain.EventTextDelta}
	events <- domain.Event{SessionID: "s1", Type: domain.EventTurnEnded}
	close(events)
	p := &recordPusher{}
	NewNotifications(titleRepo{}).Watch(context.Background(), events, p)
	if len(p.got) != 1 || p.got[0].Tag != "turn-s1" {
		t.Fatalf("pushed %+v", p.got)
	}
}

type watchedSet map[domain.SessionID]bool

func (w watchedSet) Watching(id domain.SessionID) bool { return w[id] }

func TestNoPushForWhatTheOwnerIsWatching(t *testing.T) {
	repo := titleRepo{"s1": {ID: "s1", Agent: domain.AgentClaude, Title: "Fix"}, "s2": {ID: "s2", Agent: domain.AgentClaude, Title: "Other"}}
	n := NewNotifications(repo).SkipWatched(watchedSet{"s1": true})
	ctx := context.Background()
	if got := n.For(ctx, domain.Event{SessionID: "s1", Type: domain.EventTurnEnded}); got != nil {
		t.Fatalf("watched turn end pushed %+v", got)
	}
	if got := n.For(ctx, domain.Event{SessionID: "s1", Type: domain.EventRequestOpened, Request: &domain.Request{ID: "r1", Title: "Run"}}); got != nil {
		t.Fatalf("watched request pushed %+v", got)
	}
	if got := n.For(ctx, domain.Event{SessionID: "s2", Type: domain.EventTurnEnded}); got == nil {
		t.Fatal("another session's turn end still pushes")
	}
	// Nothing was shown for r1, so its answer has nothing to close.
	if got := n.For(ctx, domain.Event{SessionID: "s1", Type: domain.EventRequestResolved, Request: &domain.Request{ID: "r1"}}); got != nil {
		t.Fatalf("closed what was never shown: %+v", got)
	}
}

func TestAnAnsweredRequestClosesItsNotificationEverywhere(t *testing.T) {
	n := NewNotifications(titleRepo{"s1": {ID: "s1", Agent: domain.AgentClaude, Title: "Fix"}})
	ctx := context.Background()
	opened := domain.Event{SessionID: "s1", Type: domain.EventRequestOpened, Request: &domain.Request{ID: "r1", Title: "Run"}}
	if n.For(ctx, opened) == nil {
		t.Fatal("request not pushed")
	}
	resolved := domain.Event{SessionID: "s1", Type: domain.EventRequestResolved, Request: &domain.Request{ID: "r1"}}
	want := Notification{Title: "Fix: answered", URL: "/s/s1", Tag: "request-r1", Close: true}
	if got := n.For(ctx, resolved); got == nil || *got != want {
		t.Fatalf("close = %+v, want %+v", got, want)
	}
	if got := n.For(ctx, resolved); got != nil {
		t.Fatalf("closed twice: %+v", got)
	}
}

func TestAgentNameNamesEveryAgent(t *testing.T) {
	for agent, want := range map[domain.AgentKind]string{
		domain.AgentClaude: "Claude", domain.AgentCodex: "Codex", domain.AgentOpenCode: "OpenCode",
		domain.AgentAntigravity: "Antigravity", domain.AgentNative: "Native",
	} {
		if got := agentName(agent); got != want {
			t.Errorf("%s: %q, want %q", agent, got, want)
		}
	}
}

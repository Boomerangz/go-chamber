package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// Input the agent never took is not in the transcript as said.
func TestFailedSteerRecordsNothing(t *testing.T) {
	m, bus, rt, id := runTurn(t, domain.AgentClaude)
	rt.mu.Lock()
	rt.steerErr = errors.New("broken pipe")
	rt.mu.Unlock()
	if err := m.Steer(context.Background(), id, "also this"); err == nil {
		t.Fatal("want steer error")
	}
	for _, ev := range bus.snapshot() {
		if ev.Item != nil && ev.Item.Text == "also this" {
			t.Fatalf("unsent input recorded: %+v", ev.Item)
		}
	}
}

// Steering into a turn the agent has just ended (its end not yet consumed)
// sends the input as the next message instead of failing it.
func TestSteerAfterTheTurnEndedSendsIt(t *testing.T) {
	m, _, rt, id := runTurn(t, domain.AgentClaude)
	rt.mu.Lock()
	rt.steerErr = fmt.Errorf("claude: %w", ErrNoActiveTurn)
	rt.mu.Unlock()
	go func() {
		time.Sleep(50 * time.Millisecond)
		rt.events <- domain.Event{SessionID: id, Type: domain.EventTurnEnded, Result: &domain.TurnResult{Text: "ok"}}
	}()
	if err := m.Steer(context.Background(), id, "also this"); err != nil {
		t.Fatal(err)
	}
	msgs := rt.sentMessages()
	if len(msgs) != 2 || msgs[1].text != "also this" {
		t.Fatalf("sent = %+v", msgs)
	}
}

// A turn whose message could not be sent ends, failed, in the transcript:
// clients that saw it start don't wait for it forever.
func TestFailedSendEndsTheTurn(t *testing.T) {
	m, _, bus, factory, _ := newTestManager(t)
	t.Cleanup(m.Close)
	snap := createClaude(t, m)
	rt := newFakeRuntime("n1")
	rt.sendErr = errors.New("broken pipe")
	factory.runtimes = []*fakeRuntime{rt}
	if err := m.SendMessage(context.Background(), snap.ID, "hi"); err == nil {
		t.Fatal("want send error")
	}
	started, ended := false, false
	for _, ev := range bus.snapshot() {
		switch ev.Type {
		case domain.EventTurnStarted:
			started = true
		case domain.EventTurnEnded:
			ended = started && ev.Result != nil && ev.Result.IsError && ev.Result.Error != ""
		}
	}
	if !ended {
		t.Fatal("no failed turn end after the start")
	}
}

// A reviewer the running agent refused is not kept.
func TestSetApprovalReviewerRuntimeErrorKeepsTheOldOne(t *testing.T) {
	m, repo, _, factory, _ := newTestManager(t)
	t.Cleanup(m.Close)
	snap := createClaude(t, m)
	ctx := context.Background()
	factory.next = &reviewerRuntime{fakeRuntime: newFakeRuntime("n1"), err: errors.New("boom")}
	if err := m.SendMessage(ctx, snap.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetApprovalReviewer(ctx, snap.ID, domain.ReviewerUser); err == nil {
		t.Fatal("want error")
	}
	if got, _ := m.GetSession(ctx, snap.ID); got.ApprovalReviewer != domain.ReviewerDefault {
		t.Fatalf("in memory: %q", got.ApprovalReviewer)
	}
	if got, _ := repo.Get(ctx, snap.ID); got.ApprovalReviewer != domain.ReviewerDefault {
		t.Fatalf("saved: %q", got.ApprovalReviewer)
	}
}

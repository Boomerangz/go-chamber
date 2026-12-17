package sessionwait

import (
	"context"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeSessions struct {
	snap domain.SessionSnapshot
	reqs []domain.Request
}

func (f *fakeSessions) GetSession(context.Context, domain.SessionID) (domain.SessionSnapshot, error) {
	return f.snap, nil
}

func (f *fakeSessions) PendingRequests(context.Context) []domain.Request {
	return f.reqs
}

func TestWaiterReturnsIdleAndNeedsAnswer(t *testing.T) {
	bus := hub.New()
	sessions := &fakeSessions{snap: domain.SessionSnapshot{ID: "s1", Status: domain.StatusIdle}}
	w := Waiter{Sessions: sessions, Events: bus}

	bus.Publish(domain.Event{Seq: 1, SessionID: "s1", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "a1", Kind: domain.ItemAssistantMessage, Text: "done"}})
	res, err := w.Wait(context.Background(), "s1", Options{Timeout: time.Second})
	if err != nil || res.Status != "idle" || res.Final != "done" || res.Seq != 1 {
		t.Fatalf("unexpected wait result: %+v err=%v", res, err)
	}

	sessions.snap.Status = domain.StatusRunning
	sessions.reqs = []domain.Request{{ID: "r1", SessionID: "s1", Kind: domain.RequestPermission, Title: "bash"}}
	bus.Publish(domain.Event{Seq: 2, SessionID: "s1", Type: domain.EventRequestOpened, Request: &sessions.reqs[0]})
	res2, err := w.Wait(context.Background(), "s1", Options{SinceSeq: 1, Timeout: time.Second})
	if err != nil || res2.Status != "needs_answer" || len(res2.Requests) != 1 || res2.Requests[0].ID != "r1" {
		t.Fatalf("unexpected needs_answer result: %+v err=%v", res2, err)
	}
}


func TestWaiterStreamingTimeoutAndStatuses(t *testing.T) {
	bus := hub.New()
	sessions := &fakeSessions{snap: domain.SessionSnapshot{
		ID:           "s1",
		Status:       domain.StatusInterrupted,
		Interruption: domain.Interruption{Reason: domain.ExitReason("process_crash"), Request: "boom"},
	}}
	w := Waiter{Sessions: sessions, Events: bus}

	res, err := w.Wait(context.Background(), "s1", Options{Timeout: time.Second})
	if err != nil || res.Status != "interrupted" || res.Error == "" {
		t.Fatalf("interrupted = %+v err=%v", res, err)
	}

	sessions.snap = domain.SessionSnapshot{ID: "s1", Status: domain.StatusDetached}
	res, err = w.Wait(context.Background(), "s1", Options{Timeout: time.Second})
	if err != nil || res.Status != "detached" {
		t.Fatalf("detached = %+v err=%v", res, err)
	}

	// Timeout when running with no turn end.
	sessions.snap = domain.SessionSnapshot{ID: "s1", Status: domain.StatusRunning}
	res, err = w.Wait(context.Background(), "s1", Options{
		Timeout: 40 * time.Millisecond,
		Recheck: 15 * time.Millisecond,
	})
	if err != nil || res.Status != "running" {
		t.Fatalf("timeout = %+v err=%v", res, err)
	}

	// Live streaming + OnEvent + TurnEnded.
	var seen int
	go func() {
		time.Sleep(15 * time.Millisecond)
		bus.Publish(domain.Event{
			SessionID: "s1",
			Type:      domain.EventItemUpdated,
			Item:      &domain.Item{ID: "t1", Kind: domain.ItemToolCall, Name: "read", Status: domain.ItemCompleted},
		})
		sessions.snap = domain.SessionSnapshot{ID: "s1", Status: domain.StatusIdle}
		bus.Publish(domain.Event{
			SessionID: "s1",
			Type:      domain.EventTurnEnded,
			Result:    &domain.TurnResult{Text: "ok"},
		})
	}()
	res, err = w.Wait(context.Background(), "s1", Options{
		Timeout:   2 * time.Second,
		ActivityN: 5,
		OnEvent: func(ev domain.Event) {
			seen++
		},
	})
	if err != nil || res.Status != "idle" || res.Final != "ok" || seen < 2 {
		t.Fatalf("live wait = %+v seen=%d err=%v", res, seen, err)
	}
}

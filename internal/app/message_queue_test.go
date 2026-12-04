package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type queueDeliveryRepo struct {
	MessageQueueRepo
	todo      []*QueuedMessage
	finished  []QueuedMessage
	onClaim   func()
	finishErr error
	current   bool
	cancelled string
}

func (r *queueDeliveryRepo) ClaimQueuedMessage(context.Context, domain.SessionID) (*QueuedMessage, error) {
	if len(r.todo) == 0 {
		return nil, nil
	}
	first := r.todo[0]
	r.todo = r.todo[1:]
	if r.onClaim != nil {
		r.onClaim()
		r.onClaim = nil
	}
	return first, nil
}

func (r *queueDeliveryRepo) FinishQueuedMessage(_ context.Context, _ domain.SessionID, id string, state QueueState, reason string) error {
	r.finished = append(r.finished, QueuedMessage{ID: id, State: state, Error: reason})
	return r.finishErr
}

func (r *queueDeliveryRepo) ScheduledMessageCurrent(context.Context, domain.SessionID, string, string) (bool, error) {
	return r.current, nil
}

func (r *queueDeliveryRepo) CancelScheduledMessages(_ context.Context, _ domain.SessionID, reason string) (bool, error) {
	r.cancelled = reason
	return true, nil
}

func newQueueDeliveryFixture(t *testing.T) (*Manager, *fakeRuntime, domain.SessionID) {
	t.Helper()
	manager, _, _, factory, _ := newTestManager(t)
	t.Cleanup(manager.Close)
	runtime := newFakeRuntime("native-thread")
	factory.runtimes = []*fakeRuntime{runtime}
	session, err := manager.CreateSession(t.Context(), domain.AgentNative, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return manager, runtime, session.ID
}

func TestMessageQueueRetriesWhenAUserTurnWinsTheClaimRace(t *testing.T) {
	manager, runtime, id := newQueueDeliveryFixture(t)
	message := &QueuedMessage{ID: "queued", Text: "Run the queued task"}
	repo := &queueDeliveryRepo{todo: []*QueuedMessage{message}, onClaim: func() {
		if err := manager.SendMessage(t.Context(), id, "Run my current turn first"); err != nil {
			t.Fatal(err)
		}
	}}
	queue := NewMessageQueue(t.Context(), manager, repo)
	if !queue.deliver(id) || len(repo.finished) != 1 || repo.finished[0].State != QueueWaiting || repo.finished[0].Error != "" {
		t.Fatalf("message was not returned to the queue: %+v", repo.finished)
	}
	if sent := runtime.sentMessages(); len(sent) != 1 || sent[0].text != "Run my current turn first" {
		t.Fatalf("unexpected messages before the active turn settled: %+v", sent)
	}
	runtime.events <- domain.Event{Type: domain.EventTurnEnded, SessionID: id}
	eventually(t, "current turn to settle", func() bool {
		session, err := manager.GetSession(t.Context(), id)
		return err == nil && session.Status == domain.StatusIdle
	})
	repo.todo = []*QueuedMessage{message}
	queue.deliver(id)
	if len(repo.finished) != 2 || repo.finished[1].State != "" {
		t.Fatalf("message was not delivered: %+v", repo.finished)
	}
	if sent := runtime.sentMessages(); len(sent) != 2 || sent[1].text != message.Text {
		t.Fatalf("unexpected delivery: %+v", sent)
	}
}

func TestMessageQueueStopsAfterAFailedManualMessage(t *testing.T) {
	manager, runtime, id := newQueueDeliveryFixture(t)
	runtime.sendErr = errors.New("provider rejected the request")
	repo := &queueDeliveryRepo{todo: []*QueuedMessage{
		{ID: "failed", Text: "First"}, {ID: "waiting", Text: "Next"},
	}}
	if NewMessageQueue(t.Context(), manager, repo).deliver(id) || len(repo.finished) != 1 || len(repo.todo) != 1 {
		t.Fatalf("manual failure should leave the next message queued: %+v, remaining %+v", repo.finished, repo.todo)
	}
	if recorded := repo.finished[0]; recorded.ID != "failed" || recorded.State != QueueFailed || !strings.Contains(recorded.Error, "provider rejected") {
		t.Fatalf("failed message was not retained for the user: %+v", recorded)
	}
}

func TestMessageQueueSkipsAStaleScheduledMessageAndContinues(t *testing.T) {
	manager, runtime, id := newQueueDeliveryFixture(t)
	repo := &queueDeliveryRepo{todo: []*QueuedMessage{
		{ID: "old", Text: "Obsolete task", Scheduled: true}, {ID: "manual", Text: "Current task"},
	}}
	NewMessageQueue(t.Context(), manager, repo).deliver(id)
	if len(repo.finished) != 2 || repo.finished[0].State != QueueFailed || repo.finished[1].State != "" {
		t.Fatalf("stale task should fail without blocking the next message: %+v", repo.finished)
	}
	if sent := runtime.sentMessages(); len(sent) != 1 || sent[0].text != "Current task" {
		t.Fatalf("unexpected delivery: %+v", sent)
	}
}

func TestMessageQueueCancelsScheduledMessagesWhenTheirSessionDisappears(t *testing.T) {
	manager, _, _ := newQueueDeliveryFixture(t)
	repo := &queueDeliveryRepo{}
	queue := NewMessageQueue(t.Context(), manager, repo)
	if queue.deliver("removed") || !strings.Contains(repo.cancelled, ErrSessionNotFound.Error()) || !strings.Contains(repo.cancelled, "removed") {
		t.Fatalf("missing session should stop delivery and cancel scheduled messages: %q", repo.cancelled)
	}
}

func TestMessageQueueStopsAndReportsWhenTheSendCannotBeRecorded(t *testing.T) {
	manager, runtime, id := newQueueDeliveryFixture(t)
	var log []string
	manager.cfg.Logf = func(format string, values ...any) {
		log = append(log, fmt.Sprintf(format, values...))
	}
	repo := &queueDeliveryRepo{
		todo:      []*QueuedMessage{{ID: "first", Text: "First"}, {ID: "next", Text: "Next"}},
		finishErr: errors.New("write failed"),
	}
	if NewMessageQueue(t.Context(), manager, repo).deliver(id) || len(repo.todo) != 1 || repo.todo[0].ID != "next" {
		t.Fatalf("a failed receipt let the queue continue: %+v", repo.todo)
	}
	if sent := runtime.sentMessages(); len(sent) != 1 || sent[0].text != "First" {
		t.Fatalf("unexpected delivery: %+v", sent)
	}
	if len(log) != 1 || !strings.Contains(log[0], "message queue: write failed") {
		t.Fatalf("failed receipt was not reported: %+v", log)
	}
}

func TestMessageQueueRejectsEmptyInputAndMissingSessions(t *testing.T) {
	manager, _, id := newQueueDeliveryFixture(t)
	queue := NewMessageQueue(t.Context(), manager, &queueDeliveryRepo{})
	if _, err := queue.Add(t.Context(), id, "  ", nil); !errors.Is(err, ErrInvalidQueuedMessage) {
		t.Fatalf("blank input = %v", err)
	}
	if _, err := queue.Add(t.Context(), "missing", "Write the report", nil); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("missing session = %v", err)
	}
}

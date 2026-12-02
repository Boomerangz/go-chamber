package app

import (
	"context"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type stuckPusher struct{ entered chan struct{} }

func (p stuckPusher) Push(ctx context.Context, _ Notification) error {
	select {
	case p.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return ctx.Err()
}

// One push service that never answers must not stop the watcher from
// taking events: the subscription behind them would fall behind and drop
// the next permission request.
func TestNotificationsKeepTakingEventsWhileAPushHangs(t *testing.T) {
	events := make(chan domain.Event)
	p := stuckPusher{entered: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		NewNotifications(titleRepo{}).Watch(ctx, events, p)
		close(done)
	}()
	for i := range 200 {
		select {
		case events <- domain.Event{SessionID: domain.SessionID(rune('a' + i%26)), Type: domain.EventTurnEnded}:
		case <-time.After(2 * time.Second):
			t.Fatalf("watcher stopped taking events after %d while a push hangs", i)
		}
	}
	<-p.entered
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Watch outlived its context")
	}
}

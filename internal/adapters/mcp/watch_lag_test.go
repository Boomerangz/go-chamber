package mcpapi

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// Watch that fell behind cannot know which resources the events it missed
// touched: it says the session list changed, and keeps watching.
func TestWatchThatLagsSaysTheListChanged(t *testing.T) {
	h := hub.New()
	s := New(Config{Events: h})
	release := make(chan struct{})
	var mu sync.Mutex
	var uris []string
	s.updated = func(_ context.Context, uri string) {
		<-release
		mu.Lock()
		uris = append(uris, uri)
		mu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Watch(ctx)
	for range 300 {
		// Touches only the session's own transcript, never the list.
		h.Publish(domain.Event{SessionID: "a", Type: domain.EventItemUpdated, Item: &domain.Item{ID: "i", Kind: domain.ItemAssistantMessage, Status: domain.ItemCompleted}})
	}
	close(release)

	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		listed := slices.Contains(uris, sessionsURI)
		mu.Unlock()
		if listed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no update for the list after missing events")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Still watching, on a subscription that is whole again.
	h.Publish(domain.Event{SessionID: "b", Type: domain.EventTurnEnded})
	for {
		mu.Lock()
		last := uris[len(uris)-1]
		mu.Unlock()
		if last == sessionsURI+"/b/diff" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("last update = %s, want session b's", last)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := h.Subscribers(); n != 1 {
		t.Fatalf("subscribers = %d, want 1", n)
	}
}

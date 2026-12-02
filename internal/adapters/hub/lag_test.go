package hub

import (
	"strings"
	"sync"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// A subscriber that misses an event must be told: the event may be the
// last of a turn, and nothing else would follow to show the gap.
func TestASubscriberThatMissesAnEventIsMarkedLagged(t *testing.T) {
	var mu sync.Mutex
	var reported []string
	h := NewLogged(&memLog{}, func(err error) {
		mu.Lock()
		reported = append(reported, err.Error())
		mu.Unlock()
	})
	sub := h.Subscribe()
	defer sub.Close()
	fine := h.Subscribe()
	defer fine.Close()

	select {
	case <-sub.Lagged():
		t.Fatal("lagged before anything was dropped")
	default:
	}
	for range cap(sub.ch) {
		h.Publish(ev("a", domain.EventTextDelta))
	}
	select {
	case <-sub.Lagged():
		t.Fatal("lagged with room left")
	default:
	}
	for len(fine.ch) > 0 {
		<-fine.Events()
	}
	h.Publish(ev("a", domain.EventTurnEnded))
	h.Publish(ev("a", domain.EventTurnEnded))
	select {
	case <-sub.Lagged():
	default:
		t.Fatal("a dropped event left the subscriber unmarked")
	}
	select {
	case <-fine.Lagged():
		t.Fatal("a subscriber that kept up is marked lagged")
	default:
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reported) != 1 || !strings.Contains(reported[0], "lagged") {
		t.Fatalf("reported = %q, want one lag report", reported)
	}
}

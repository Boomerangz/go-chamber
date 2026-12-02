package hub

import (
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

// A deleted session's numbering and buffer go with it; otherwise every
// session ever deleted stays in memory.
func TestARemovedSessionIsForgotten(t *testing.T) {
	for name, h := range map[string]*Hub{"memory": New(), "logged": NewLogged(&memLog{}, nil)} {
		t.Run(name, func(t *testing.T) {
			h.Publish(ev("a", domain.EventTurnStarted))
			h.Publish(ev("b", domain.EventTurnStarted))
			sub := h.Subscribe()
			defer sub.Close()
			h.Publish(ev("a", domain.EventSessionRemoved))
			if got := <-sub.Events(); got.Type != domain.EventSessionRemoved {
				t.Fatalf("subscriber got %v", got.Type)
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			_, seq := h.seq["a"]
			_, buf := h.buf["a"]
			_, loaded := h.loaded["a"]
			if seq || buf || loaded {
				t.Fatalf("still kept: seq %v buf %v loaded %v", seq, buf, loaded)
			}
			if h.seq["b"] != 1 {
				t.Fatal("forgot another session")
			}
		})
	}
}

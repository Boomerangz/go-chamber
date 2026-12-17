// Package hub is the in-process event bus and replay buffer for normalized
// session events. It implements app.EventBus.
package hub

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// DefaultBufferSize is how many recent events per session are kept for
// replay.
const DefaultBufferSize = 2048

// LoggedBufferSize bounds the buffer when a log keeps history; it then
// holds only events the log failed to store.
// ponytail: a log outage longer than this loses events from replay.
const LoggedBufferSize = 256

// Hub fans out events to subscribers and keeps a bounded replay buffer per
// session.
type Hub struct {
	mu      sync.Mutex
	timings timings
	bufSize int
	seq     map[domain.SessionID]domain.Seq
	buf     map[domain.SessionID][]domain.Event
	subs    map[*Subscriber]struct{}

	// log persists events when set; seq numbering then continues from it.
	log     app.EventLog
	onError func(error)
	loaded  map[domain.SessionID]bool
	// lost marks sessions with events the log failed to store; their history
	// fills the gaps from the buffer.
	lost map[domain.SessionID]bool
}

func New() *Hub { return NewWithBuffer(DefaultBufferSize) }

func NewWithBuffer(bufSize int) *Hub {
	if bufSize <= 0 {
		bufSize = DefaultBufferSize
	}
	return &Hub{
		bufSize: bufSize,
		seq:     map[domain.SessionID]domain.Seq{},
		buf:     map[domain.SessionID][]domain.Event{},
		subs:    map[*Subscriber]struct{}{},
	}
}

// Publish assigns the next sequence number for the session, stores the event
// for replay and delivers it to current subscribers.
// NewLogged returns a hub that persists every event to log and serves
// history from it, so replay survives restarts. onError receives log
// failures; the in-memory buffer keeps working without the log.
func NewLogged(log app.EventLog, onError func(error)) *Hub {
	h := NewWithBuffer(LoggedBufferSize)
	h.log = log
	h.onError = onError
	h.loaded = map[domain.SessionID]bool{}
	h.lost = map[domain.SessionID]bool{}
	return h
}

func (h *Hub) fail(err error) {
	if err != nil && h.onError != nil {
		h.onError(err)
	}
}

func (h *Hub) Publish(ev domain.Event) domain.Event {
	// The publisher may keep mutating its item; stored and sent copies must not change.
	ev = domain.DetachItems([]domain.Event{ev})[0]
	if ev.At.IsZero() {
		ev.At = time.Now().UTC()
	}
	if ev.Request != nil {
		req := *ev.Request
		ev.Request = &req
	}
	waitStart := time.Now()
	h.mu.Lock()
	waited := time.Since(waitStart)
	h.timings.published++
	h.timings.waitTotal += waited
	h.timings.waitMax = max(h.timings.waitMax, waited)
	if h.log != nil && !h.loaded[ev.SessionID] {
		last, err := h.log.LastSeq(context.Background(), ev.SessionID)
		if err != nil {
			h.fail(err)
			// The stored numbering is unknown, and reusing a stored seq would
			// lose the event. Continue above anything the log can hold.
			// ponytail: assumes the log never averaged more than one event per
			// millisecond; persist a high-water mark if that ever breaks.
			last = domain.Seq(time.Now().UnixMilli())
		}
		if last > h.seq[ev.SessionID] {
			h.seq[ev.SessionID] = last
		}
		h.loaded[ev.SessionID] = true
	}
	h.seq[ev.SessionID]++
	ev.Seq = h.seq[ev.SessionID]
	if h.log == nil {
		h.buffer(ev)
	} else {
		// Under the lock so events are stored in seq order.
		persistStart := time.Now()
		err := h.log.Append(context.Background(), ev)
		duration := time.Since(persistStart)
		h.timings.calls++
		h.timings.persistTotal += duration
		h.timings.persistMax = max(h.timings.persistMax, duration)
		if err != nil {
			h.timings.errors++
			h.lost[ev.SessionID] = true
			// The log serves everything else; keep only what it lost.
			h.buffer(ev)
			h.fail(err)
		}
	}
	// Delivery is nonblocking; keep it under the sequence lock so concurrent
	// publishers cannot send a later event before this one.
	for sub := range h.subs {
		sub.deliver(ev)
	}
	if ev.Type == domain.EventSessionRemoved {
		// The session's log is erased next; a session kept after all
		// numbers on from the log again.
		delete(h.seq, ev.SessionID)
		delete(h.buf, ev.SessionID)
		delete(h.loaded, ev.SessionID)
		delete(h.lost, ev.SessionID)
	}
	h.mu.Unlock()
	return ev
}

// buffer keeps ev for replay, dropping the oldest beyond bufSize.
// Callers hold h.mu.
func (h *Hub) buffer(ev domain.Event) {
	buf := h.buf[ev.SessionID]
	buf = append(buf, ev)
	if len(buf) > h.bufSize {
		buf = buf[len(buf)-h.bufSize:]
	}
	h.buf[ev.SessionID] = buf
}

// History returns buffered events for a session with Seq greater than since.
func (h *Hub) History(session domain.SessionID, since domain.Seq) []domain.Event {
	if h.log != nil {
		events, err := h.log.History(context.Background(), session, since)
		if err == nil {
			return h.fillLost(session, since, events)
		}
		h.fail(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.buffered(session, since, nil)
}

// Requests returns the session's request opened/resolved events.
func (h *Hub) Requests(session domain.SessionID) []domain.Event {
	if h.log != nil {
		events, err := h.log.Requests(context.Background(), session)
		if err == nil {
			return requestsOnly(h.fillLost(session, 0, events))
		}
		h.fail(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return requestsOnly(h.buffered(session, 0, nil))
}

func requestsOnly(events []domain.Event) []domain.Event {
	out := events[:0:0]
	for _, ev := range events {
		if ev.Type == domain.EventRequestOpened || ev.Type == domain.EventRequestResolved {
			out = append(out, ev)
		}
	}
	return out
}

// fillLost adds buffered events the log failed to store to its history.
func (h *Hub) fillLost(session domain.SessionID, since domain.Seq, events []domain.Event) []domain.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.lost[session] {
		return events
	}
	stored := make(map[domain.Seq]bool, len(events))
	for _, ev := range events {
		stored[ev.Seq] = true
	}
	events = append(events, h.buffered(session, since, stored)...)
	slices.SortFunc(events, func(a, b domain.Event) int { return cmp.Compare(a.Seq, b.Seq) })
	return events
}

// buffered returns buffered events after since that are not in skip.
// Callers hold h.mu.
func (h *Hub) buffered(session domain.SessionID, since domain.Seq, skip map[domain.Seq]bool) []domain.Event {
	var out []domain.Event
	for _, ev := range h.buf[session] {
		if ev.Seq > since && !skip[ev.Seq] {
			out = append(out, ev)
		}
	}
	return out
}

// LastSeq is the session's last assigned seq, 0 when it has none.
func (h *Hub) LastSeq(session domain.SessionID) domain.Seq {
	h.mu.Lock()
	defer h.mu.Unlock()
	last := h.seq[session]
	if h.log != nil && !h.loaded[session] {
		stored, err := h.log.LastSeq(context.Background(), session)
		h.fail(err)
		last = max(last, stored)
	}
	return last
}

// Subscribe returns a subscriber that receives newly published events.
func (h *Hub) Subscribe() *Subscriber {
	s := &Subscriber{hub: h, ch: make(chan domain.Event, 256), done: make(chan struct{}), lagged: make(chan struct{})}
	h.mu.Lock()
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	return s
}

// Subscribers is the number of live subscribers.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

func (h *Hub) unsubscribe(s *Subscriber) {
	h.mu.Lock()
	delete(h.subs, s)
	h.mu.Unlock()
}

// Subscriber is one live event stream. Call Close when done.
type Subscriber struct {
	hub       *Hub
	ch        chan domain.Event
	done      chan struct{}
	closeOnce sync.Once
	// lagged is closed on the first event dropped for this subscriber.
	lagged  chan struct{}
	lagOnce sync.Once
}

func (s *Subscriber) Events() <-chan domain.Event { return s.ch }

// Lagged is closed once an event could not be delivered because the
// subscriber fell behind. What it saw since is incomplete: a stream to a
// client should end so the client resyncs, a watcher should look again.
func (s *Subscriber) Lagged() <-chan struct{} { return s.lagged }

// Done is closed when the subscriber is closed.
func (s *Subscriber) Done() <-chan struct{} { return s.done }

// Close stops delivery and unregisters the subscriber. Safe to call twice.
func (s *Subscriber) Close() {
	s.closeOnce.Do(func() {
		s.hub.unsubscribe(s)
		close(s.done)
	})
}

func (s *Subscriber) deliver(ev domain.Event) {
	select {
	case s.ch <- ev:
	case <-s.done:
	default:
		// Slow consumer: drop the event rather than hold up every session,
		// and mark the subscriber so it does not take its stream as whole.
		s.lagOnce.Do(func() {
			close(s.lagged)
			s.hub.fail(fmt.Errorf("event subscriber lagged: dropped %s seq %d of session %s", ev.Type, ev.Seq, ev.SessionID))
		})
	}
}

var _ app.EventBus = (*Hub)(nil)

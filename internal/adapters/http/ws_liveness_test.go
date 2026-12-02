package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func dialEventSocket(t *testing.T, ctx context.Context, url string) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.Dial(ctx, url+"/api/ws", &websocket.DialOptions{ //nolint:bodyclose // a successful upgrade has no body to close
		HTTPHeader: http.Header{"Cookie": {"gc_token=" + testToken}},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	c.SetReadLimit(-1)
	t.Cleanup(func() { _ = c.CloseNow() })
	var hello map[string]string
	if err := wsjson.Read(ctx, c, &hello); err != nil || hello["type"] != "server.version" {
		t.Fatalf("hello = %v, err %v", hello, err)
	}
	return c
}

// A socket whose subscriber missed events is closed with StatusLagged: the
// page reconnects and reloads, instead of waiting on an event that will
// never come.
func TestEventSocketClosesWhenItsSubscriberLags(t *testing.T) {
	events := hub.New()
	ts := httptest.NewServer(newSessionsServer(&fakeSessions{}, events))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := dialEventSocket(t, ctx, ts.URL)
	waitSubscribers(t, events, 1)

	// Large events fill the socket's buffers while the client reads none,
	// then the subscriber's channel.
	big := strings.Repeat("x", 64<<10)
	for range 600 {
		events.Publish(domain.Event{SessionID: "a", Type: domain.EventTextDelta, Delta: &domain.Delta{ItemID: "i", Text: big}})
	}
	for {
		_, _, err := c.Read(ctx)
		if err == nil {
			continue
		}
		if got := websocket.CloseStatus(err); got != StatusLagged {
			t.Fatalf("closed with %v (%v), want StatusLagged", got, err)
		}
		break
	}
	waitSubscribers(t, events, 0)
}

// A peer that stops answering pings (a laptop asleep, a dropped network)
// is let go instead of looking online forever.
func TestEventSocketDropsAPeerThatStopsAnsweringPings(t *testing.T) {
	setPingTiming(t, 20*time.Millisecond, 50*time.Millisecond)
	events := hub.New()
	ts := httptest.NewServer(newSessionsServer(&fakeSessions{}, events))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = dialEventSocket(t, ctx, ts.URL) // never read again: pongs are never sent
	waitSubscribers(t, events, 0)
}

// A peer that answers pings stays.
func TestEventSocketKeepsAPeerThatAnswersPings(t *testing.T) {
	setPingTiming(t, 20*time.Millisecond, time.Second)
	events := hub.New()
	ts := httptest.NewServer(newSessionsServer(&fakeSessions{}, events))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := dialEventSocket(t, ctx, ts.URL)
	go func() { _, _, _ = c.Read(ctx) }() // answers pings while it waits
	time.Sleep(300 * time.Millisecond)
	if events.Subscribers() != 1 {
		t.Fatalf("subscribers = %d, want the socket kept", events.Subscribers())
	}
}

func setPingTiming(t *testing.T, every, within time.Duration) {
	t.Helper()
	pingTiming.Lock()
	was := [2]time.Duration{pingTiming.every, pingTiming.within}
	pingTiming.every, pingTiming.within = every, within
	pingTiming.Unlock()
	t.Cleanup(func() {
		pingTiming.Lock()
		pingTiming.every, pingTiming.within = was[0], was[1]
		pingTiming.Unlock()
	})
}

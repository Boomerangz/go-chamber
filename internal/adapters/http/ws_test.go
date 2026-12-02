package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/domain"
	"github.com/igorzygin/go-chamber/internal/wire"
)

func TestWebSocketStreamsEvents(t *testing.T) {
	events := hub.New()
	ts := httptest.NewServer(newSessionsServer(&fakeSessions{}, events))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, ts.URL+"/api/ws", &websocket.DialOptions{ //nolint:bodyclose // a successful upgrade has no body to close
		HTTPHeader: http.Header{"Cookie": {"gc_token=" + testToken}},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = c.CloseNow() }()
	var hello map[string]any
	if err := wsjson.Read(ctx, c, &hello); err != nil || hello["type"] != "server.version" {
		t.Fatalf("hello = %v, err %v", hello, err)
	}

	// Publish until the subscriber is registered; the transport, like the
	// real client, fetches history separately for anything published earlier.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				events.Publish(domain.Event{SessionID: "a", Type: domain.EventTurnStarted})
			}
		}
	}()

	var got domain.Event
	if err := wsjson.Read(ctx, c, &got); err != nil {
		t.Fatalf("read: %v", err)
	}
	if got.SessionID != "a" || got.Type != domain.EventTurnStarted {
		t.Fatalf("event = %+v", got)
	}
}

func TestWebSocketVersionSurvivesRestartButChangesWithBuild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, version := range []string{"build-a", "build-a", "build-b"} {
		ts := httptest.NewServer(NewServer(Config{Token: testToken, Events: hub.New(), Version: version}))
		c := dialEvents(ctx, t, ts.URL)
		var got wire.ServerVersionFrame
		err := wsjson.Read(ctx, c, &got)
		_ = c.CloseNow()
		ts.Close()
		if err != nil || got.Type != wire.FrameServerVersion || got.Version != version {
			t.Fatalf("hello = %+v, want version %q, err %v", got, version, err)
		}
		if got.Protocol != wire.ProtocolVersion {
			t.Fatalf("protocol = %d, want %d", got.Protocol, wire.ProtocolVersion)
		}
	}
}

func TestWebSocketRequiresAuth(t *testing.T) {
	events := hub.New()
	ts := httptest.NewServer(newSessionsServer(&fakeSessions{}, events))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, ts.URL+"/api/ws", nil) //nolint:bodyclose // dial fails before a body exists
	if err == nil {
		_ = c.CloseNow()
		t.Fatal("want dial error without token")
	}
}

func TestWebSocketRejectsCrossOrigin(t *testing.T) {
	events := hub.New()
	ts := httptest.NewServer(newSessionsServer(&fakeSessions{}, events))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, ts.URL+"/api/ws", &websocket.DialOptions{ //nolint:bodyclose // dial fails before a body exists
		HTTPHeader: http.Header{"Cookie": {"gc_token=" + testToken}, "Origin": {"http://127.0.0.1:1"}},
	})
	if err == nil {
		_ = c.CloseNow()
		t.Fatal("want cross-origin dial to fail")
	}
}

func TestWebSocketUnsubscribesWhenClientLeaves(t *testing.T) {
	events := hub.New()
	ts := httptest.NewServer(newSessionsServer(&fakeSessions{}, events))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, ts.URL+"/api/ws", &websocket.DialOptions{ //nolint:bodyclose // a successful upgrade has no body to close
		HTTPHeader: http.Header{"Cookie": {"gc_token=" + testToken}},
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	waitSubscribers(t, events, 1)
	_ = c.Close(websocket.StatusNormalClosure, "bye")
	waitSubscribers(t, events, 0)
}

func waitSubscribers(t *testing.T, events *hub.Hub, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for events.Subscribers() != want {
		if time.Now().After(deadline) {
			t.Fatalf("subscribers = %d, want %d", events.Subscribers(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

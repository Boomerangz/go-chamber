package webpush

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
)

// A push service that never answers must not hold a push forever.
func TestPushGivesUpOnAnEndpointThatHangs(t *testing.T) {
	defer func(d time.Duration) { sendTimeout = d }(sendTimeout)
	sendTimeout = 100 * time.Millisecond
	release := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer hang.Close()
	defer close(release)

	s, err := Open(t.TempDir(), "mailto:owner@localhost")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Subscribe(Subscription{Endpoint: hang.URL, Keys: browserKeys(t)}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Push(context.Background(), app.Notification{Title: "t", Tag: "x"}) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a hung endpoint reported success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Push waited on a hung endpoint")
	}
}

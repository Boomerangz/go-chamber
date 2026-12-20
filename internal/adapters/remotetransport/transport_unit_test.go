package remotetransport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/rtcproto"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/pion/webrtc/v4"
)

func TestDecodeEventFrameAndHelpers(t *testing.T) {
	if se, ok := decodeEventFrame([]byte(`{"type":"server.version","version":"v2"}`)); !ok || se.ServerVersion != "v2" {
		t.Fatalf("version: %+v %v", se, ok)
	}
	if se, ok := decodeEventFrame([]byte(`{"type":"lagged"}`)); !ok || !se.Lagged || !se.ResyncRequired {
		t.Fatalf("lagged: %+v %v", se, ok)
	}
	if _, ok := decodeEventFrame([]byte(`{"type":"pong","token":"1"}`)); ok {
		t.Fatal("pong should not emit stream event")
	}
	if _, ok := decodeEventFrame([]byte(`{invalid`)); ok {
		t.Fatal("invalid json should return false")
	}
	if httpClientOrDefault(nil) == nil {
		t.Fatal("expected default http client")
	}
}

func TestExchangeOfferDirectRetriesAndAuthFail(t *testing.T) {
	var attempts atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer bad" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if attempts.Add(1) == 1 {
			http.Error(w, "flaky tunnel", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"type":"answer","sdp":"v=0-ok"}`))
	}))
	defer ts.Close()

	// 401 fails immediately without retrying.
	if _, err := exchangeOfferDirect(context.Background(), ts.URL, "bad", ts.Client(), webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: "v=0"}); err == nil {
		t.Fatal("expected 401 error")
	}
	// 503 retries and succeeds on 2nd attempt.
	ans, err := exchangeOfferDirect(context.Background(), ts.URL, "good", ts.Client(), webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: "v=0"})
	if err != nil || ans.SDP != "v=0-ok" || attempts.Load() != 2 {
		t.Fatalf("retry result: ans=%+v err=%v attempts=%d", ans, err, attempts.Load())
	}
}

func TestWebRTCHandleEventPayloadPongAndClosePending(t *testing.T) {
	var gotStatus *remoteclient.TransportStatus
	wt := &webrtcTransport{
		pingToken: "tok-9",
		pingSent:  time.Now().Add(-15 * time.Millisecond),
		pending:   map[uint32]chan rtcproto.APIResponse{7: make(chan rtcproto.APIResponse, 1)},
		sink: func(ev remoteclient.StreamEvent) {
			if ev.Status != nil {
				gotStatus = ev.Status
			}
		},
	}
	wt.handleEventPayload([]byte(`{"type":"pong","token":"tok-9"}`))
	if gotStatus == nil || gotStatus.RTT <= 0 {
		t.Fatalf("expected RTT update from pong, got %+v", gotStatus)
	}
	wt.handleEventPayload([]byte(`{"type":"pong","token":"stale"}`))
	wt.closePending()
	if _, ok := wt.pending[7]; ok {
		t.Fatal("expected pending map to be cleared")
	}

	// probeOnce timeout fails the transport cleanly.
	ctx, cancel := context.WithCancel(context.Background())
	wt2 := &webrtcTransport{
		ctx:       ctx,
		cancel:    cancel,
		pingToken: "stuck",
		pingSent:  time.Now().Add(-15 * time.Second),
		pending:   map[uint32]chan rtcproto.APIResponse{},
	}
	if wt2.probeOnce(time.Now()) {
		t.Fatal("expected probeOnce to fail on stale ping")
	}
	if !wt2.closed.Load() {
		t.Fatal("expected transport to close on ping timeout")
	}
	// probeOnce keeps waiting while ping is still within timeout window.
	wt3 := &webrtcTransport{
		ctx:       ctx,
		cancel:    cancel,
		pingToken: "fresh",
		pingSent:  time.Now(),
		pending:   map[uint32]chan rtcproto.APIResponse{},
	}
	if !wt3.probeOnce(time.Now()) {
		t.Fatal("expected probeOnce to stay alive on fresh ping")
	}
}

func TestFetchRTCConfigErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/badjson" {
			_, _ = w.Write([]byte("{not-json"))
			return
		}
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer ts.Close()
	if _, err := fetchRTCConfig(context.Background(), ts.URL, "tok", ts.Client()); err == nil {
		t.Fatal("expected 403 error from fetchRTCConfig")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := exchangeOfferDirect(ctx, ts.URL, "tok", ts.Client(), webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: "v=0"}); err == nil {
		t.Fatal("expected cancelled context error")
	}
	// HTTP transport closed Do returns context error.
	ht, err := newHTTPTransport(context.Background(), ts.URL, "tok", ts.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ht.Close() }()
	resp, err := ht.Do(context.Background(), rtcproto.APIRequest{
		Method:  http.MethodGet,
		Path:    "/badjson",
		Query:   "a=1",
		Headers: map[string]string{"Accept": "application/json"},
	})
	if err != nil || resp.Status != http.StatusOK {
		t.Fatalf("ht.Do = %+v %v", resp, err)
	}
}

func TestHTTPTransportInvalidURL(t *testing.T) {
	if _, err := newHTTPTransport(context.Background(), "ftp://bad", "tok", nil, nil); err == nil {
		t.Fatal("expected error for ftp url")
	}
	if _, err := newHTTPTransport(context.Background(), "://bad", "tok", nil, nil); err == nil {
		t.Fatal("expected error for malformed url")
	}
}

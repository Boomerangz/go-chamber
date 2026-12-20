package rtcsignal

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRelayEndToEndEncryptedExchange(t *testing.T) {
	relay := NewRelay(RelayConfig{OfferTimeout: 3 * time.Second})
	ts := httptest.NewServer(relay.Handler())
	defer ts.Close()

	// Health endpoint works.
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz: resp=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()

	secret := "shared-server-token-123"
	client, err := NewClient(ts.URL, secret, ts.Client())
	if err != nil {
		t.Fatal(err)
	}

	// Before host connects, offer returns 503.
	if _, err := client.ExchangeOffer(context.Background(), SDPMessage{Type: "offer", SDP: "v=0"}); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("expected 503 when host offline, got %v", err)
	}

	// Start outbound host client.
	hostCtx, cancelHost := context.WithCancel(context.Background())
	defer cancelHost()
	hostReady := make(chan struct{}, 1)
	host, err := NewHostClient(HostConfig{
		BaseURL: ts.URL,
		Secret:  secret,
		Answer: func(_ context.Context, offer SDPMessage) (SDPMessage, error) {
			return SDPMessage{Type: "answer", SDP: "ans:" + offer.SDP}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		hostReady <- struct{}{}
		host.Run(hostCtx)
	}()
	<-hostReady

	// Wait briefly until host connects to relay room.
	var ans SDPMessage
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ans, err = client.ExchangeOffer(context.Background(), SDPMessage{Type: "offer", SDP: "v=0-offer"})
		if err == nil {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("ExchangeOffer failed: %v", err)
	}
	if ans.Type != "answer" || ans.SDP != "ans:v=0-offer" {
		t.Fatalf("unexpected answer: %+v", ans)
	}

	// Wrong secret targets a different room -> 503.
	otherClient, err := NewClient(ts.URL, "different-secret", ts.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := otherClient.ExchangeOffer(context.Background(), SDPMessage{Type: "offer", SDP: "x"}); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("wrong secret should hit offline room, got %v", err)
	}

	// Tampered envelope sent directly to the host's room is rejected by host crypto.
	room := DeriveRoomID(secret)
	badReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/rooms/"+room+"/offer", bytes.NewBufferString(`{"offerId":"abc","nonce":"AAAAAAAAAAAAAAAA","ciphertext":"BBBBBBBBBBBBBBBBBBBBBB"}`))
	badResp, err := ts.Client().Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("tampered offer status = %d, want 502", badResp.StatusCode)
	}

	// Invalid room id / bad body -> 400.
	r400, err := http.Post(ts.URL+"/v1/rooms/short/offer", "application/json", bytes.NewBufferString(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = r400.Body.Close()
	if r400.StatusCode != http.StatusBadRequest {
		t.Fatalf("short room status = %d, want 400", r400.StatusCode)
	}
	rHost400, err := http.Get(ts.URL + "/v1/rooms/short/host")
	if err != nil {
		t.Fatal(err)
	}
	_ = rHost400.Body.Close()
	if rHost400.StatusCode != http.StatusBadRequest {
		t.Fatalf("short host room status = %d, want 400", rHost400.StatusCode)
	}
	rInc, err := http.Post(ts.URL+"/v1/rooms/"+room+"/offer", "application/json", bytes.NewBufferString(`{"offerId":"only"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = rInc.Body.Close()
	if rInc.StatusCode != http.StatusBadRequest {
		t.Fatalf("incomplete offer status = %d, want 400", rInc.StatusCode)
	}
}

func TestHostAndClientURLValidation(t *testing.T) {
	if _, err := NewHostClient(HostConfig{BaseURL: "https://ok", Secret: "", Answer: func(context.Context, SDPMessage) (SDPMessage, error) { return SDPMessage{}, nil }}); err == nil {
		t.Fatal("expected error for empty secret")
	}
	if _, err := NewHostClient(HostConfig{BaseURL: "https://ok", Secret: "s", Answer: nil}); err == nil {
		t.Fatal("expected error for nil answer")
	}
	if _, err := NewHostClient(HostConfig{BaseURL: "ftp://bad", Secret: "s", Answer: func(context.Context, SDPMessage) (SDPMessage, error) { return SDPMessage{}, nil }}); err == nil {
		t.Fatal("expected error for ftp host url")
	}
	if _, err := NewHostClient(HostConfig{BaseURL: "https://signal.example.com", Secret: "s", Answer: func(context.Context, SDPMessage) (SDPMessage, error) { return SDPMessage{}, nil }}); err != nil {
		t.Fatalf("https host url: %v", err)
	}
	if _, err := NewClient("https://ok", "", nil); err == nil {
		t.Fatal("expected error for empty secret")
	}
	if _, err := NewClient("ftp://bad", "s", nil); err == nil {
		t.Fatal("expected error for ftp client url")
	}
	if _, err := NewClient("wss://signal.example.com", "s", nil); err != nil {
		t.Fatalf("wss should convert to https: %v", err)
	}
	if _, err := NewClient("ws://signal.example.com", "s", nil); err != nil {
		t.Fatalf("ws should convert to http: %v", err)
	}
}

func TestRelayTimeoutAndHostError(t *testing.T) {
	relay := NewRelay(RelayConfig{OfferTimeout: 150 * time.Millisecond})
	ts := httptest.NewServer(relay.Handler())
	defer ts.Close()

	secret := "timeout-test-secret"
	client, err := NewClient(ts.URL, secret, ts.Client())
	if err != nil {
		t.Fatal(err)
	}

	// Host returns an explicit error on answer.
	hostCtx, cancelHost := context.WithCancel(context.Background())
	host, err := NewHostClient(HostConfig{
		BaseURL: ts.URL,
		Secret:  secret,
		Answer: func(_ context.Context, offer SDPMessage) (SDPMessage, error) {
			if offer.SDP == "slow" {
				time.Sleep(400 * time.Millisecond)
				return SDPMessage{Type: "answer", SDP: "late"}, nil
			}
			return SDPMessage{}, context.DeadlineExceeded
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go host.Run(hostCtx)
	defer cancelHost()

	// Wait for host to register and get the answer error (502).
	var gotErr error
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, gotErr = client.ExchangeOffer(context.Background(), SDPMessage{Type: "offer", SDP: "fail"})
		if gotErr != nil && strings.Contains(gotErr.Error(), "502") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if gotErr == nil || !strings.Contains(gotErr.Error(), "502") {
		t.Fatalf("expected 502 from host error, got %v", gotErr)
	}

	// Slow host triggers 504 gateway timeout.
	_, err = client.ExchangeOffer(context.Background(), SDPMessage{Type: "offer", SDP: "slow"})
	if err == nil || !strings.Contains(err.Error(), "504") {
		t.Fatalf("expected 504 timeout, got %v", err)
	}

	// Second host replaces first host cleanly.
	host2Ctx, cancelHost2 := context.WithCancel(context.Background())
	defer cancelHost2()
	host2, _ := NewHostClient(HostConfig{
		BaseURL: ts.URL,
		Secret:  secret,
		Answer: func(_ context.Context, _ SDPMessage) (SDPMessage, error) {
			return SDPMessage{Type: "answer", SDP: "from-host-2"}, nil
		},
	})
	go host2.Run(host2Ctx)

	var ans SDPMessage
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ans, err = client.ExchangeOffer(context.Background(), SDPMessage{Type: "offer", SDP: "ok"})
		if err == nil && ans.SDP == "from-host-2" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil || ans.SDP != "from-host-2" {
		t.Fatalf("host takeover failed: ans=%+v err=%v", ans, err)
	}
}

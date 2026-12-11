package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestRTCSettingsPersistAndGateSignaling(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	store, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	e := newTermEnv(t)
	server := func(store *sqlite.Store) http.Handler {
		return NewServer(Config{Token: testToken, Terminals: e.terms, RTCSettings: store.RTCSettings()})
	}
	h := server(store)
	defer func() { _ = store.Close() }()
	const settingsURL = "/api/settings/webrtc"
	check := func(method, url, body string, want int, response string) {
		t.Helper()
		got := do(h, authed(method, url, body))
		if got.Code != want || (response != "" && got.Body.String() != response+"\n") {
			t.Fatalf("%s %s: %d %s", method, url, got.Code, got.Body.String())
		}
	}
	const disabled = `{"enabled":false,"iceServers":[],"interface":""}`
	const enabled = `{"enabled":true,"iceServers":[{"urls":["stun:stun.example.org:3478"]}],"interface":"en12"}`
	for _, method := range []string{"GET", "PUT"} {
		if got := do(h, httptest.NewRequest(method, settingsURL, nil)); got.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: %d", method, got.Code)
		}
	}
	check("GET", settingsURL, "", 200, disabled)
	check("GET", "/api/rtc/config", "", 200, `{"enabled":false,"iceServers":[]}`)
	check("POST", "/api/terminals/missing/rtc", `{}`, 503, `{"error":"WebRTC is disabled"}`)
	check("PUT", settingsURL, enabled, 200, enabled)
	check("PUT", settingsURL, `{"enabled":true,"iceServers":[{"urls":["turn:stun.example.org"]}]}`, 400, "")
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	h = server(store)
	check("GET", settingsURL, "", 200, enabled)
	check("GET", "/api/rtc/config", "", 200, `{"enabled":true,"iceServers":[{"urls":["stun:stun.example.org:3478"]}]}`)
	check("POST", "/api/terminals/missing/rtc", `{}`, 404, "")
	check("PUT", settingsURL, disabled, 200, disabled)
	check("POST", "/api/terminals/missing/rtc", `{}`, 503, `{"error":"WebRTC is disabled"}`)
}

func TestDisablingRTCCancelsPendingAndActivePeers(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	s := server{cfg: Config{RTCSettings: store.RTCSettings()}}
	set := func(enabled bool) {
		t.Helper()
		if err := s.saveRTCSettings(ctx, domain.RTCSettings{Enabled: enabled}); err != nil {
			t.Fatal(err)
		}
	}
	set(true)
	_, peer, err := s.rtcOfferSettings(ctx)
	if err != nil || peer == nil || peer.Err() != nil {
		t.Fatalf("missing RTC lifecycle: %v", err)
	}
	set(false)
	if peer.Err() == nil {
		t.Fatal("existing peer was not cancelled")
	}
	set(true)
	_, next, err := s.rtcOfferSettings(ctx)
	if err != nil || next == nil || next.Err() != nil {
		t.Fatalf("RTC lifecycle was not re-enabled: %v", err)
	}
	set(false)
}

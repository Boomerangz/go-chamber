package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/adapters/rtcproto"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
	"github.com/pion/webrtc/v4"
)

type stubFolderReader map[string][]app.FolderEntry

func (s stubFolderReader) ReadFolder(dir string) ([]app.FolderEntry, error) {
	return s[dir], nil
}

func TestRemoteRTCControlPlaneLoopback(t *testing.T) {
	events := hub.New()
	folders := app.NewFolders(app.FoldersConfig{
		Home: "/home/test",
		Reader: stubFolderReader{
			"/home/test": {{Name: "proj", Repo: true}},
		},
	})
	lifecycle, cancelLifecycle := context.WithCancel(context.Background())
	defer cancelLifecycle()

	h := NewServer(Config{
		Token:       testToken,
		Version:     "test-v1",
		Events:      events,
		Folders:     folders,
		Presence:    app.NewPresence(),
		RTCSettings: fixedRTCSettings{domain.RTCSettings{Enabled: true}},
		Lifecycle:   lifecycle,
	})
	ts := httptest.NewServer(h)
	defer ts.Close()

	// Create client Pion peer with loopback candidates enabled.
	se := webrtc.SettingEngine{}
	se.SetIncludeLoopbackCandidate(true)
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pc.Close() }()

	ordered := true
	apiDC, err := pc.CreateDataChannel(rtcproto.ChannelAPI, &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		t.Fatal(err)
	}
	eventsDC, err := pc.CreateDataChannel(rtcproto.ChannelEvents, &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		t.Fatal(err)
	}

	apiOpen := make(chan struct{})
	eventsOpen := make(chan struct{})
	apiDC.OnOpen(func() { close(apiOpen) })
	eventsDC.OnOpen(func() { close(eventsOpen) })

	apiAsm := rtcproto.NewAssembler(rtcproto.MaxRespBytes)
	apiResps := make(chan rtcproto.Message, 8)
	apiDC.OnMessage(func(m webrtc.DataChannelMessage) {
		msg, done, err := apiAsm.Feed(m.Data)
		if err == nil && done {
			apiResps <- msg
		}
	})

	evtAsm := rtcproto.NewAssembler(rtcproto.MaxRespBytes)
	evtMsgs := make(chan []byte, 16)
	eventsDC.OnMessage(func(m webrtc.DataChannelMessage) {
		msg, done, err := evtAsm.Feed(m.Data)
		if err == nil && done {
			evtMsgs <- msg.Payload
		}
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		t.Fatal(err)
	}
	<-gathered

	body, _ := json.Marshal(pc.LocalDescription())
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/remote/rtc", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/remote/rtc status = %d", resp.StatusCode)
	}
	var answer webrtc.SessionDescription
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		t.Fatal(err)
	}
	if err := pc.SetRemoteDescription(answer); err != nil {
		t.Fatal(err)
	}

	select {
	case <-apiOpen:
	case <-time.After(8 * time.Second):
		t.Fatal("api DataChannel did not open")
	}
	select {
	case <-eventsOpen:
	case <-time.After(8 * time.Second):
		t.Fatal("events DataChannel did not open")
	}

	callAPI := func(streamID uint32, r rtcproto.APIRequest) rtcproto.APIResponse {
		t.Helper()
		raw, _ := rtcproto.MarshalJSON(r)
		for _, frame := range rtcproto.Chunk(streamID, rtcproto.FrameRequest, raw) {
			if err := apiDC.Send(frame); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case msg := <-apiResps:
			var out rtcproto.APIResponse
			if err := rtcproto.UnmarshalJSON(msg.Payload, &out); err != nil {
				t.Fatal(err)
			}
			return out
		case <-time.After(5 * time.Second):
			t.Fatal("API response timeout")
			return rtcproto.APIResponse{}
		}
	}

	// 1. Call /api/folders over WebRTC DataChannel.
	folderResp := callAPI(1, rtcproto.APIRequest{Method: http.MethodGet, Path: "/api/folders"})
	if folderResp.Status != http.StatusOK || !bytes.Contains(folderResp.Body, []byte(`"proj"`)) {
		t.Fatalf("GET /api/folders over RTC = %d %s", folderResp.Status, string(folderResp.Body))
	}

	// 2. Security: non-/api/ path and /api/remote/rtc recursion are forbidden.
	forb := callAPI(2, rtcproto.APIRequest{Method: http.MethodGet, Path: "/login"})
	if forb.Status != http.StatusForbidden {
		t.Fatalf("/login status = %d, want 403", forb.Status)
	}
	recForb := callAPI(3, rtcproto.APIRequest{Method: http.MethodPost, Path: "/api/remote/rtc"})
	if recForb.Status != http.StatusForbidden {
		t.Fatalf("/api/remote/rtc status = %d, want 403", recForb.Status)
	}
	badMethod := callAPI(4, rtcproto.APIRequest{Method: "TRACE", Path: "/api/health"})
	if badMethod.Status != http.StatusMethodNotAllowed {
		t.Fatalf("TRACE status = %d, want 405", badMethod.Status)
	}

	// 3. Events channel: subscribe, sync with ping -> pong, then verify filtering & delivery.
	if err := eventsDC.SendText(`{"type":"subscribe","sessionId":"s1"}`); err != nil {
		t.Fatal(err)
	}
	if err := eventsDC.SendText(`{"type":"presence","client":"cli1","sessionId":"s1","visible":true,"focused":true}`); err != nil {
		t.Fatal(err)
	}
	if err := eventsDC.SendText(`{"type":"ping","token":"tok1"}`); err != nil {
		t.Fatal(err)
	}

	sawVersion, sawPong, sawDelta := false, false, false
	deadline := time.After(5 * time.Second)
	for !sawVersion || !sawPong {
		select {
		case raw := <-evtMsgs:
			if bytes.Contains(raw, []byte(`"server.version"`)) {
				sawVersion = true
			}
			if bytes.Contains(raw, []byte(`"pong"`)) && bytes.Contains(raw, []byte(`"tok1"`)) {
				sawPong = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for version/pong: version=%v pong=%v", sawVersion, sawPong)
		}
	}

	events.Publish(domain.Event{
		SessionID: "s2",
		Type:      domain.EventTextDelta,
		Delta:     &domain.Delta{ItemID: "i2", Text: "filtered-out"},
	})
	events.Publish(domain.Event{
		SessionID: "s1",
		Type:      domain.EventTextDelta,
		Delta:     &domain.Delta{ItemID: "i1", Text: "hello-rtc"},
	})

	for !sawDelta {
		select {
		case raw := <-evtMsgs:
			if bytes.Contains(raw, []byte(`"hello-rtc"`)) {
				sawDelta = true
			}
			if bytes.Contains(raw, []byte(`"filtered-out"`)) {
				t.Fatalf("received filtered-out session s2 delta: %s", string(raw))
			}
		case <-deadline:
			t.Fatalf("timed out waiting for s1 delta")
		}
	}
}

func TestRemoteRTCDisabledAndInvalidOffer(t *testing.T) {
	h := NewServer(Config{
		Token:       testToken,
		RTCSettings: fixedRTCSettings{domain.RTCSettings{Enabled: false}},
	})
	got := do(h, authed(http.MethodPost, "/api/remote/rtc", `{"type":"offer","sdp":"v=0"}`))
	if got.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled status = %d, want 503", got.Code)
	}

	hOn := NewServer(Config{
		Token:       testToken,
		RTCSettings: fixedRTCSettings{domain.RTCSettings{Enabled: true}},
	})
	got = do(hOn, authed(http.MethodPost, "/api/remote/rtc", `{"type":"answer","sdp":"v=0"}`))
	if got.Code != http.StatusBadRequest {
		t.Fatalf("non-offer status = %d, want 400", got.Code)
	}

	// Invalid signalingUrl rejected in PUT /api/settings/webrtc.
	got = do(hOn, authed(http.MethodPut, "/api/settings/webrtc", `{"enabled":true,"iceServers":[],"signalingUrl":"ftp://bad"}`))
	if got.Code != http.StatusBadRequest {
		t.Fatalf("invalid signalingUrl status = %d, want 400", got.Code)
	}
}

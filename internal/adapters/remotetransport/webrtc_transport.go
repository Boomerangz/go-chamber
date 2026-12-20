package remotetransport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/rtcnet"
	"github.com/igorzygin/go-chamber/internal/adapters/rtcproto"
	"github.com/igorzygin/go-chamber/internal/adapters/rtcsignal"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
	"github.com/pion/webrtc/v4"
)

type rtcConfigResponse struct {
	Enabled    bool               `json:"enabled"`
	ICEServers []domain.ICEServer `json:"iceServers"`
}

// webrtcTransport connects directly to go-chamber over Pion WebRTC DataChannels
// (chamber-api-v1 + chamber-events-v1).
type webrtcTransport struct {
	pc       *webrtc.PeerConnection
	apiDC    *webrtc.DataChannel
	eventsDC *webrtc.DataChannel
	sink     eventSink
	onDrop   func(error)

	ctx    context.Context
	cancel context.CancelFunc
	closed atomic.Bool

	sendMu  sync.Mutex
	evtMu   sync.Mutex
	nextID  atomic.Uint32
	pending map[uint32]chan rtcproto.APIResponse
	pendMu  sync.Mutex

	pingMu    sync.Mutex
	pingToken string
	pingSent  time.Time
	pingSeq   atomic.Uint64

	statMu sync.Mutex
	status remoteclient.TransportStatus
}

type dialWebRTCOptions struct {
	Profile          remoteclient.ServerProfile
	Token            string
	HTTPClient       *http.Client
	IncludeLoopback  bool
	Sink             eventSink
	OnDrop           func(error)
	SignalingAttempt string // "direct" or "rendezvous"
}

func dialWebRTC(ctx context.Context, opts dialWebRTCOptions) (*webrtcTransport, error) {
	iceServers := append([]domain.ICEServer(nil), opts.Profile.ICEServers...)
	if opts.SignalingAttempt == "direct" {
		srvCfg, err := fetchRTCConfig(ctx, opts.Profile.URL, opts.Token, opts.HTTPClient)
		if err != nil {
			return nil, err
		}
		if !srvCfg.Enabled {
			return nil, errors.New("server WebRTC is disabled")
		}
		iceServers = mergeICEServers(srvCfg.ICEServers, iceServers)
	}

	wcfg := webrtc.Configuration{}
	for _, s := range iceServers {
		wcfg.ICEServers = append(wcfg.ICEServers, webrtc.ICEServer{
			URLs: s.URLs, Username: s.Username, Credential: s.Credential,
		})
	}
	se := webrtc.SettingEngine{}
	if name := strings.TrimSpace(opts.Profile.Interface); name != "" {
		inet, err := rtcnet.NewInterfaceNet(name)
		if err != nil {
			return nil, fmt.Errorf("bind interface %s: %w", name, err)
		}
		se.SetNet(inet)
		se.SetInterfaceFilter(func(candidate string) bool { return candidate == name })
		se.SetIncludeLoopbackCandidate(opts.IncludeLoopback || inet.Iface.Flags&net.FlagLoopback != 0)
	} else if opts.IncludeLoopback {
		se.SetIncludeLoopbackCandidate(true)
	}
	se.SetSTUNGatherTimeout(6 * time.Second)
	se.SetICETimeouts(5*time.Second, 20*time.Second, 2*time.Second)

	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(wcfg)
	if err != nil {
		return nil, err
	}
	ordered := true
	apiDC, err := pc.CreateDataChannel(rtcproto.ChannelAPI, &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	eventsDC, err := pc.CreateDataChannel(rtcproto.ChannelEvents, &webrtc.DataChannelInit{Ordered: &ordered})
	if err != nil {
		_ = pc.Close()
		return nil, err
	}

	peerCtx, peerCancel := context.WithCancel(context.Background())
	t := &webrtcTransport{
		pc:       pc,
		apiDC:    apiDC,
		eventsDC: eventsDC,
		sink:     opts.Sink,
		onDrop:   opts.OnDrop,
		ctx:      peerCtx,
		cancel:   peerCancel,
		pending:  make(map[uint32]chan rtcproto.APIResponse),
		status: remoteclient.TransportStatus{
			Mode:          opts.Profile.EffectiveTransport(),
			Active:        "connecting",
			Route:         "unknown",
			SignalingUsed: opts.SignalingAttempt,
		},
	}

	apiOpen := make(chan struct{})
	eventsOpen := make(chan struct{})
	var apiOnce, evOnce sync.Once
	apiDC.OnOpen(func() { apiOnce.Do(func() { close(apiOpen) }) })
	eventsDC.OnOpen(func() { evOnce.Do(func() { close(eventsOpen) }) })

	apiAsm := rtcproto.NewAssembler(rtcproto.MaxRespBytes)
	apiDC.OnMessage(func(m webrtc.DataChannelMessage) {
		if m.IsString {
			return
		}
		frame, done, err := apiAsm.Feed(m.Data)
		if err != nil {
			t.fail(err)
			return
		}
		if !done || frame.Type != rtcproto.FrameResponse {
			return
		}
		var resp rtcproto.APIResponse
		if err := rtcproto.UnmarshalJSON(frame.Payload, &resp); err != nil {
			t.fail(err)
			return
		}
		t.deliverResponse(frame.StreamID, resp)
	})

	evtAsm := rtcproto.NewAssembler(rtcproto.MaxRespBytes)
	eventsDC.OnMessage(func(m webrtc.DataChannelMessage) {
		var payload []byte
		if m.IsString {
			payload = m.Data
		} else {
			frame, done, err := evtAsm.Feed(m.Data)
			if err != nil {
				t.fail(err)
				return
			}
			if !done {
				return
			}
			payload = frame.Payload
		}
		t.handleEventPayload(payload)
	})

	apiDC.OnClose(func() { t.fail(errors.New("RTC api channel closed")) })
	eventsDC.OnClose(func() { t.fail(errors.New("RTC events channel closed")) })
	apiDC.OnError(func(err error) { t.fail(err) })
	eventsDC.OnError(func(err error) { t.fail(err) })
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed || state == webrtc.PeerConnectionStateDisconnected {
			t.fail(fmt.Errorf("RTC peer %s", state.String()))
		}
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		_ = t.Close()
		return nil, err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		_ = t.Close()
		return nil, err
	}
	select {
	case <-gathered:
	case <-ctx.Done():
		_ = t.Close()
		return nil, ctx.Err()
	}

	var answer webrtc.SessionDescription
	switch opts.SignalingAttempt {
	case "direct":
		answer, err = exchangeOfferDirect(ctx, opts.Profile.URL, opts.Token, opts.HTTPClient, *pc.LocalDescription())
	case "rendezvous":
		secret := strings.TrimSpace(opts.Profile.SignalingSecret)
		if secret == "" {
			secret = opts.Token
		}
		answer, err = exchangeOfferRendezvous(ctx, opts.Profile.SignalingURL, secret, opts.HTTPClient, *pc.LocalDescription())
	default:
		err = fmt.Errorf("unknown signaling attempt %q", opts.SignalingAttempt)
	}
	if err != nil {
		_ = t.Close()
		return nil, err
	}
	if err := pc.SetRemoteDescription(answer); err != nil {
		_ = t.Close()
		return nil, err
	}

	// Wait for both DataChannels to open before returning.
	waitBoth := func(ch <-chan struct{}) error {
		select {
		case <-ch:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-peerCtx.Done():
			return errors.New("RTC peer failed before channels opened")
		}
	}
	if err := waitBoth(apiOpen); err != nil {
		_ = t.Close()
		return nil, err
	}
	if err := waitBoth(eventsOpen); err != nil {
		_ = t.Close()
		return nil, err
	}

	t.updateRoute()
	t.statMu.Lock()
	t.status.Active = "webrtc"
	t.status.Connected = true
	t.status.LastError = ""
	st := t.status
	t.statMu.Unlock()
	if t.sink != nil {
		t.sink(remoteclient.StreamEvent{Status: &st})
	}
	go t.probeLoop()
	return t, nil
}

func (t *webrtcTransport) Do(ctx context.Context, req rtcproto.APIRequest) (rtcproto.APIResponse, error) {
	if t.closed.Load() {
		return rtcproto.APIResponse{}, errors.New("WebRTC transport closed")
	}
	raw, err := rtcproto.MarshalJSON(req)
	if err != nil {
		return rtcproto.APIResponse{}, err
	}
	id := t.nextID.Add(1)
	ch := make(chan rtcproto.APIResponse, 1)
	t.pendMu.Lock()
	t.pending[id] = ch
	t.pendMu.Unlock()
	defer func() {
		t.pendMu.Lock()
		delete(t.pending, id)
		t.pendMu.Unlock()
	}()

	frames := rtcproto.Chunk(id, rtcproto.FrameRequest, raw)
	t.sendMu.Lock()
	for _, f := range frames {
		if err := t.apiDC.Send(f); err != nil {
			t.sendMu.Unlock()
			t.fail(err)
			return rtcproto.APIResponse{}, err
		}
	}
	t.sendMu.Unlock()

	select {
	case resp, ok := <-ch:
		if !ok {
			return rtcproto.APIResponse{}, errors.New("WebRTC transport closed")
		}
		if resp.Error != "" && resp.Status == 0 {
			return resp, errors.New(resp.Error)
		}
		return resp, nil
	case <-ctx.Done():
		t.sendMu.Lock()
		_ = t.apiDC.Send(rtcproto.CancelFrame(id))
		t.sendMu.Unlock()
		return rtcproto.APIResponse{}, ctx.Err()
	case <-t.ctx.Done():
		return rtcproto.APIResponse{}, errors.New("WebRTC transport closed")
	}
}

func (t *webrtcTransport) SetSubscribedSession(id domain.SessionID) {
	if t.closed.Load() {
		return
	}
	data, _ := json.Marshal(rtcproto.ControlMessage{Type: "subscribe", SessionID: string(id)})
	t.evtMu.Lock()
	_ = t.eventsDC.SendText(string(data))
	t.evtMu.Unlock()
}

func (t *webrtcTransport) Status() remoteclient.TransportStatus {
	t.statMu.Lock()
	defer t.statMu.Unlock()
	return t.status
}

func (t *webrtcTransport) Close() error {
	if t.closed.Swap(true) {
		return nil
	}
	t.cancel()
	t.closePending()
	_ = t.apiDC.Close()
	_ = t.eventsDC.Close()
	return t.pc.Close()
}

func (t *webrtcTransport) fail(err error) {
	if t.closed.Swap(true) {
		return
	}
	t.cancel()
	t.closePending()
	t.statMu.Lock()
	t.status.Connected = false
	t.status.Active = "disconnected"
	if err != nil {
		t.status.LastError = err.Error()
	}
	t.statMu.Unlock()
	go func() {
		if t.pc != nil {
			_ = t.pc.Close()
		}
		if t.onDrop != nil {
			t.onDrop(err)
		}
	}()
}

func (t *webrtcTransport) deliverResponse(id uint32, resp rtcproto.APIResponse) {
	t.pendMu.Lock()
	ch := t.pending[id]
	t.pendMu.Unlock()
	if ch != nil {
		select {
		case ch <- resp:
		default:
		}
	}
}

func (t *webrtcTransport) closePending() {
	t.pendMu.Lock()
	for id, ch := range t.pending {
		close(ch)
		delete(t.pending, id)
	}
	t.pendMu.Unlock()
}

func (t *webrtcTransport) handleEventPayload(raw []byte) {
	var ctl rtcproto.ControlMessage
	if json.Unmarshal(raw, &ctl) == nil && ctl.Type == "pong" {
		t.pingMu.Lock()
		if t.pingToken != "" && t.pingToken == ctl.Token {
			rtt := time.Since(t.pingSent)
			t.pingToken = ""
			t.pingMu.Unlock()
			t.statMu.Lock()
			t.status.RTT = rtt
			st := t.status
			t.statMu.Unlock()
			if t.sink != nil {
				t.sink(remoteclient.StreamEvent{Status: &st})
			}
			return
		}
		t.pingMu.Unlock()
		return
	}
	if se, ok := decodeEventFrame(raw); ok && t.sink != nil {
		t.sink(se)
	}
}

func (t *webrtcTransport) probeLoop() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-t.ctx.Done():
			return
		case <-ticker.C:
			if !t.probeOnce(time.Now()) {
				return
			}
		}
	}
}

func (t *webrtcTransport) probeOnce(now time.Time) bool {
	t.pingMu.Lock()
	if t.pingToken != "" && now.Sub(t.pingSent) > 10*time.Second {
		t.pingMu.Unlock()
		t.fail(errors.New("WebRTC ping timeout"))
		return false
	}
	if t.pingToken == "" {
		tok := strconv.FormatUint(t.pingSeq.Add(1), 10)
		t.pingToken = tok
		t.pingSent = now
		t.pingMu.Unlock()
		data, _ := json.Marshal(rtcproto.ControlMessage{Type: "ping", Token: tok})
		t.evtMu.Lock()
		err := t.eventsDC.SendText(string(data))
		t.evtMu.Unlock()
		if err != nil {
			t.fail(err)
			return false
		}
	} else {
		t.pingMu.Unlock()
	}
	if t.pc != nil {
		t.updateRoute()
	}
	return true
}

func (t *webrtcTransport) updateRoute() {
	stats := t.pc.GetStats()
	route, proto := "unknown", ""
	var selected *webrtc.ICECandidatePairStats
	for _, s := range stats {
		if pair, ok := s.(webrtc.ICECandidatePairStats); ok && pair.Nominated && pair.State == webrtc.StatsICECandidatePairStateSucceeded {
			p := pair
			selected = &p
			break
		}
	}
	if selected != nil {
		local, _ := stats[selected.LocalCandidateID].(webrtc.ICECandidateStats)
		remote, _ := stats[selected.RemoteCandidateID].(webrtc.ICECandidateStats)
		if local.CandidateType == webrtc.ICECandidateTypeRelay || remote.CandidateType == webrtc.ICECandidateTypeRelay {
			route = "relay"
		} else {
			route = "direct"
		}
		proto = strings.ToLower(local.Protocol)
	}
	t.statMu.Lock()
	changed := t.status.Route != route || t.status.Protocol != proto
	t.status.Route = route
	t.status.Protocol = proto
	st := t.status
	t.statMu.Unlock()
	if changed && t.sink != nil {
		t.sink(remoteclient.StreamEvent{Status: &st})
	}
}

func fetchRTCConfig(ctx context.Context, baseURL, token string, hc *http.Client) (rtcConfigResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, trimBaseURL(baseURL)+"/api/rtc/config", nil)
	if err != nil {
		return rtcConfigResponse{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := httpClientOrDefault(hc).Do(req)
	if err != nil {
		return rtcConfigResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return rtcConfigResponse{}, fmt.Errorf("GET /api/rtc/config HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out rtcConfigResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return rtcConfigResponse{}, err
	}
	return out, nil
}

func exchangeOfferDirect(ctx context.Context, baseURL, token string, hc *http.Client, offer webrtc.SessionDescription) (webrtc.SessionDescription, error) {
	body, err := json.Marshal(offer)
	if err != nil {
		return webrtc.SessionDescription{}, err
	}
	endpoint := trimBaseURL(baseURL) + "/api/remote/rtc"
	var lastErr error
	for attempt := range 3 {
		if attempt > 0 {
			timer := time.NewTimer(time.Duration(attempt) * 400 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return webrtc.SessionDescription{}, ctx.Err()
			case <-timer.C:
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return webrtc.SessionDescription{}, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := httpClientOrDefault(hc).Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		_ = resp.Body.Close()
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if resp.StatusCode == http.StatusOK {
			var ans webrtc.SessionDescription
			if err := json.Unmarshal(raw, &ans); err != nil {
				return webrtc.SessionDescription{}, err
			}
			return ans, nil
		}
		lastErr = fmt.Errorf("POST /api/remote/rtc HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			return webrtc.SessionDescription{}, lastErr
		}
	}
	return webrtc.SessionDescription{}, lastErr
}

func exchangeOfferRendezvous(ctx context.Context, signalingURL, secret string, hc *http.Client, offer webrtc.SessionDescription) (webrtc.SessionDescription, error) {
	client, err := rtcsignal.NewClient(signalingURL, secret, httpClientOrDefault(hc))
	if err != nil {
		return webrtc.SessionDescription{}, err
	}
	ans, err := client.ExchangeOffer(ctx, rtcsignal.SDPMessage{
		Type: offer.Type.String(),
		SDP:  offer.SDP,
	})
	if err != nil {
		return webrtc.SessionDescription{}, err
	}
	return webrtc.SessionDescription{
		Type: webrtc.SDPTypeAnswer,
		SDP:  ans.SDP,
	}, nil
}

func mergeICEServers(a, b []domain.ICEServer) []domain.ICEServer {
	out := make([]domain.ICEServer, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	return out
}

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/igorzygin/dsx/internal/adapters/hub"
	"github.com/igorzygin/dsx/internal/adapters/rtcnet"
	"github.com/igorzygin/dsx/internal/adapters/rtcproto"
	"github.com/igorzygin/dsx/internal/app"
	"github.com/igorzygin/dsx/internal/app/terminal"
	"github.com/igorzygin/dsx/internal/domain"
	"github.com/pion/webrtc/v4"
)

var (
	ErrRemoteRTCDisabled    = errors.New("WebRTC is disabled")
	ErrRemoteRTCTooMany     = errors.New("too many remote RTC connections")
	ErrRemoteRTCInvalid     = errors.New("invalid RTC offer")
	ErrRemoteRTCUnavailable = errors.New("RTC interface is unavailable")
)

// RemoteRTCConfig configures the server-side WebRTC control-plane bridge for
// remote CLI clients (chamber-api-v1 + chamber-events-v1 DataChannels).
type RemoteRTCConfig struct {
	Version     string
	Events      *hub.Hub
	Presence    PresenceTracker
	RTCSettings terminal.RTCSettingsRepo
	Lifecycle   context.Context
}

// RemoteRTCGroup mounts POST /api/remote/rtc onto the authenticated server mux
// and exposes HandleOffer for external rendezvous signaling.
type RemoteRTCGroup struct {
	cfg       RemoteRTCConfig
	mux       http.Handler
	slots     chan struct{}
	lifecycle rtcLifecycle
}

const (
	maxRemoteRTCSlots    = 32
	maxRemoteRTCSDPBytes = 128 << 10
)

func NewRemoteRTCGroup(cfg RemoteRTCConfig) *RemoteRTCGroup {
	return &RemoteRTCGroup{
		cfg:   cfg,
		slots: make(chan struct{}, maxRemoteRTCSlots),
	}
}

func (g *RemoteRTCGroup) Name() string { return "remote-rtc" }

func (g *RemoteRTCGroup) Mount(mux *http.ServeMux) {
	g.mux = mux
	mux.HandleFunc("POST /api/remote/rtc", g.handleHTTP)
}

// CancelPeers closes all active remote CLI WebRTC peers (e.g. when WebRTC is disabled).
func (g *RemoteRTCGroup) CancelPeers() {
	g.lifecycle.mu.Lock()
	if g.lifecycle.cancel != nil {
		g.lifecycle.cancel()
		g.lifecycle.ctx, g.lifecycle.cancel = nil, nil
	}
	g.lifecycle.mu.Unlock()
}

func (g *RemoteRTCGroup) loadSettings(ctx context.Context) (domain.RTCSettings, context.Context, error) {
	if g.cfg.RTCSettings == nil {
		return domain.RTCSettings{}, nil, nil
	}
	settings, err := g.cfg.RTCSettings.LoadRTCSettings(ctx)
	if err != nil || !settings.Enabled {
		return settings, nil, err
	}
	g.lifecycle.mu.Lock()
	defer g.lifecycle.mu.Unlock()
	if g.lifecycle.ctx == nil {
		parent := g.cfg.Lifecycle
		if parent == nil {
			parent = context.Background()
		}
		g.lifecycle.ctx, g.lifecycle.cancel = context.WithCancel(parent)
	}
	return settings, g.lifecycle.ctx, nil
}

func (g *RemoteRTCGroup) handleHTTP(w http.ResponseWriter, r *http.Request) {
	var offer webrtc.SessionDescription
	if !decode(w, r, &offer) {
		return
	}
	ans, err := g.HandleOffer(r.Context(), offer)
	if err != nil {
		switch {
		case errors.Is(err, ErrRemoteRTCDisabled), errors.Is(err, ErrRemoteRTCUnavailable):
			writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: err.Error()})
		case errors.Is(err, ErrRemoteRTCTooMany):
			writeJSON(w, http.StatusTooManyRequests, errorBody{Error: err.Error()})
		case errors.Is(err, ErrRemoteRTCInvalid):
			writeJSON(w, http.StatusBadRequest, errorBody{Error: err.Error()})
		default:
			log.Printf("remote rtc offer error: %v", err)
			writeJSON(w, http.StatusInternalServerError, errorBody{Error: "internal server error", Code: "internal_error"})
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, ans)
}

// HandleOffer validates an already-authenticated SDP offer, opens a WebRTC
// PeerConnection serving chamber-api-v1 and chamber-events-v1, and returns the
// gathered SDP answer.
func (g *RemoteRTCGroup) HandleOffer(reqCtx context.Context, offer webrtc.SessionDescription) (*webrtc.SessionDescription, error) {
	rtc, parent, err := g.loadSettings(reqCtx)
	if err != nil {
		return nil, err
	}
	if !rtc.Enabled {
		return nil, ErrRemoteRTCDisabled
	}
	if offer.Type != webrtc.SDPTypeOffer || len(offer.SDP) == 0 || len(offer.SDP) > maxRemoteRTCSDPBytes {
		return nil, ErrRemoteRTCInvalid
	}
	select {
	case g.slots <- struct{}{}:
	default:
		return nil, ErrRemoteRTCTooMany
	}

	ctx, cancel := context.WithCancel(parent)
	config := webrtc.Configuration{}
	for _, s := range rtc.ICEServers {
		config.ICEServers = append(config.ICEServers, webrtc.ICEServer{
			URLs: s.URLs, Username: s.Username, Credential: s.Credential,
		})
	}
	se := webrtc.SettingEngine{}
	if name := rtc.Interface; name != "" {
		inet, err := rtcnet.NewInterfaceNet(name)
		if err != nil {
			cancel()
			<-g.slots
			return nil, ErrRemoteRTCUnavailable
		}
		se.SetNet(inet)
		se.SetInterfaceFilter(func(candidate string) bool { return candidate == name })
		se.SetIncludeLoopbackCandidate(inet.Iface.Flags&net.FlagLoopback != 0)
	}
	se.SetSTUNGatherTimeout(8 * time.Second)
	se.SetICETimeouts(5*time.Second, 35*time.Second, 2*time.Second)

	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(config)
	if err != nil {
		cancel()
		<-g.slots
		return nil, fmt.Errorf("RTC configuration failed: %w", err)
	}

	peer := &remoteRTCPeer{
		g:        g,
		ctx:      ctx,
		cancel:   cancel,
		opened:   make(chan struct{}),
		inflight: make(map[uint32]context.CancelFunc),
	}

	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			cancel()
		}
	})
	pc.OnDataChannel(peer.onDataChannel)

	go func() {
		defer func() {
			peer.cancelInflight()
			_ = pc.Close()
			<-g.slots
		}()
		timer := time.NewTimer(45 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			cancel()
			return
		case <-peer.opened:
		}
		<-ctx.Done()
	}()

	succeeded := false
	defer func() {
		if !succeeded {
			cancel()
		}
	}()

	if err := pc.SetRemoteDescription(offer); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRemoteRTCInvalid, err)
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return nil, fmt.Errorf("%w: answer failed", ErrRemoteRTCInvalid)
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return nil, fmt.Errorf("RTC gathering failed: %w", err)
	}
	select {
	case <-gathered:
	case <-reqCtx.Done():
		return nil, reqCtx.Err()
	case <-ctx.Done():
		return nil, errors.New("RTC connection expired")
	}
	succeeded = true
	return pc.LocalDescription(), nil
}

type remoteRTCPeer struct {
	g      *RemoteRTCGroup
	ctx    context.Context
	cancel context.CancelFunc
	opened chan struct{}

	mu         sync.Mutex
	apiDC      *webrtc.DataChannel
	eventsDC   *webrtc.DataChannel
	openCount  int
	apiSendMu  sync.Mutex
	evtSendMu  sync.Mutex
	evtSeq     atomic.Uint32
	inflight   map[uint32]context.CancelFunc
	filterSess domain.SessionID
}

func (p *remoteRTCPeer) onDataChannel(dc *webrtc.DataChannel) {
	if !dc.Ordered() || dc.MaxPacketLifeTime() != nil || dc.MaxRetransmits() != nil {
		p.cancel()
		return
	}
	p.mu.Lock()
	switch dc.Label() {
	case rtcproto.ChannelAPI:
		if p.apiDC != nil {
			p.mu.Unlock()
			p.cancel()
			return
		}
		p.apiDC = dc
	case rtcproto.ChannelEvents:
		if p.eventsDC != nil {
			p.mu.Unlock()
			p.cancel()
			return
		}
		p.eventsDC = dc
	default:
		p.mu.Unlock()
		p.cancel()
		return
	}
	p.mu.Unlock()

	dc.OnClose(p.cancel)
	dc.OnError(func(error) { p.cancel() })

	if dc.Label() == rtcproto.ChannelAPI {
		asm := rtcproto.NewAssembler(rtcproto.MaxReqBytes)
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			if msg.IsString {
				return
			}
			frame, done, err := asm.Feed(msg.Data)
			if err != nil {
				p.cancel()
				return
			}
			if !done {
				return
			}
			if frame.Type == rtcproto.FrameCancel {
				p.cancelStream(frame.StreamID)
				return
			}
			if frame.Type != rtcproto.FrameRequest {
				p.cancel()
				return
			}
			go p.handleAPIRequest(dc, frame.StreamID, frame.Payload)
		})
	} else {
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			p.handleEventControl(dc, msg.Data)
		})
	}

	dc.OnOpen(func() {
		p.mu.Lock()
		p.openCount++
		ready := p.openCount == 2
		evDC := p.eventsDC
		p.mu.Unlock()
		if ready {
			close(p.opened)
			go p.streamEvents(evDC)
		}
	})
}

func (p *remoteRTCPeer) cancelStream(id uint32) {
	p.mu.Lock()
	cancel := p.inflight[id]
	delete(p.inflight, id)
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (p *remoteRTCPeer) cancelInflight() {
	p.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(p.inflight))
	for id, fn := range p.inflight {
		cancels = append(cancels, fn)
		delete(p.inflight, id)
	}
	p.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

func (p *remoteRTCPeer) handleAPIRequest(dc *webrtc.DataChannel, streamID uint32, raw []byte) {
	var req rtcproto.APIRequest
	if err := rtcproto.UnmarshalJSON(raw, &req); err != nil {
		p.sendAPIResponse(dc, streamID, rtcproto.APIResponse{Status: http.StatusBadRequest, Error: "invalid request JSON"})
		return
	}
	if !allowedRemoteMethod(req.Method) {
		p.sendAPIResponse(dc, streamID, rtcproto.APIResponse{Status: http.StatusMethodNotAllowed, Error: "method not allowed"})
		return
	}
	cleanPath := path.Clean(req.Path)
	if !strings.HasPrefix(cleanPath, "/api/") || cleanPath == "/api/remote/rtc" || cleanPath == "/api/ws" {
		p.sendAPIResponse(dc, streamID, rtcproto.APIResponse{Status: http.StatusForbidden, Error: "path not allowed over remote RTC"})
		return
	}
	if p.g.mux == nil {
		p.sendAPIResponse(dc, streamID, rtcproto.APIResponse{Status: http.StatusServiceUnavailable, Error: "server mux unavailable"})
		return
	}

	reqCtx, reqCancel := context.WithCancel(p.ctx)
	p.mu.Lock()
	p.inflight[streamID] = reqCancel
	p.mu.Unlock()
	defer func() {
		p.cancelStream(streamID)
		reqCancel()
	}()

	target := cleanPath
	if req.Query != "" {
		target += "?" + req.Query
	}
	u, err := url.Parse(target)
	if err != nil {
		p.sendAPIResponse(dc, streamID, rtcproto.APIResponse{Status: http.StatusBadRequest, Error: "invalid request URL"})
		return
	}
	httpReq, err := http.NewRequestWithContext(reqCtx, req.Method, u.String(), bytes.NewReader(req.Body))
	if err != nil {
		p.sendAPIResponse(dc, streamID, rtcproto.APIResponse{Status: http.StatusBadRequest, Error: "invalid request"})
		return
	}
	httpReq.Host = "remote-rtc.local"
	for k, v := range req.Headers {
		if strings.EqualFold(k, "Content-Type") || strings.EqualFold(k, "Accept") {
			httpReq.Header.Set(k, v)
		}
	}

	rec := newBoundedRecorder(rtcproto.MaxRespBytes)
	p.g.mux.ServeHTTP(rec, httpReq)
	if reqCtx.Err() != nil {
		return
	}
	if rec.overflow {
		p.sendAPIResponse(dc, streamID, rtcproto.APIResponse{Status: http.StatusBadGateway, Error: "response exceeds RTC limit"})
		return
	}
	headers := map[string]string{}
	if ct := rec.Header().Get("Content-Type"); ct != "" {
		headers["Content-Type"] = ct
	}
	p.sendAPIResponse(dc, streamID, rtcproto.APIResponse{
		Status:  rec.status,
		Headers: headers,
		Body:    rec.buf.Bytes(),
	})
}

func allowedRemoteMethod(m string) bool {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func (p *remoteRTCPeer) sendAPIResponse(dc *webrtc.DataChannel, streamID uint32, resp rtcproto.APIResponse) {
	data, err := rtcproto.MarshalJSON(resp)
	if err != nil {
		return
	}
	frames := rtcproto.Chunk(streamID, rtcproto.FrameResponse, data)
	p.apiSendMu.Lock()
	defer p.apiSendMu.Unlock()
	for _, frame := range frames {
		if !p.waitBuffer(dc) || dc.Send(frame) != nil {
			p.cancel()
			return
		}
	}
}

func (p *remoteRTCPeer) sendEventPayload(dc *webrtc.DataChannel, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	id := p.evtSeq.Add(1)
	frames := rtcproto.Chunk(id, rtcproto.FrameResponse, data)
	p.evtSendMu.Lock()
	defer p.evtSendMu.Unlock()
	for _, frame := range frames {
		if !p.waitBuffer(dc) {
			return p.ctx.Err()
		}
		if err := dc.Send(frame); err != nil {
			return err
		}
	}
	return nil
}

func (p *remoteRTCPeer) waitBuffer(dc *webrtc.DataChannel) bool {
	for dc.BufferedAmount() > 256<<10 {
		select {
		case <-p.ctx.Done():
			return false
		case <-time.After(10 * time.Millisecond):
		}
	}
	return p.ctx.Err() == nil
}

func (p *remoteRTCPeer) handleEventControl(dc *webrtc.DataChannel, data []byte) {
	var ctl rtcproto.ControlMessage
	if json.Unmarshal(data, &ctl) != nil {
		return
	}
	switch ctl.Type {
	case "ping":
		if len(ctl.Token) <= 64 {
			_ = p.sendEventPayload(dc, rtcproto.ControlMessage{Type: "pong", Token: ctl.Token})
		}
	case "subscribe":
		p.mu.Lock()
		p.filterSess = domain.SessionID(ctl.SessionID)
		p.mu.Unlock()
	case "presence":
		if p.g.cfg.Presence != nil && ctl.Client != "" {
			p.g.cfg.Presence.Report(app.Look{
				Client:  ctl.Client,
				Session: domain.SessionID(ctl.SessionID),
				Visible: ctl.Visible,
				Focused: ctl.Focused,
			})
		}
	}
}

func (p *remoteRTCPeer) matchesFilter(ev domain.Event) bool {
	p.mu.Lock()
	filter := p.filterSess
	p.mu.Unlock()
	if filter == "" || ev.SessionID == filter {
		return true
	}
	switch ev.Type {
	case domain.EventSessionState, domain.EventSessionRemoved, domain.EventQuota,
		domain.EventRequestOpened, domain.EventRequestResolved:
		return true
	default:
		return false
	}
}

func (p *remoteRTCPeer) streamEvents(dc *webrtc.DataChannel) {
	defer p.cancel()
	if err := p.sendEventPayload(dc, rtcproto.ControlMessage{Type: "server.version", Version: p.g.cfg.Version}); err != nil {
		return
	}
	var active <-chan string
	if p.g.cfg.Presence != nil {
		updates, stop := p.g.cfg.Presence.Subscribe()
		defer stop()
		active = updates
		if err := p.sendEventPayload(dc, rtcproto.ControlMessage{Type: "presence", Active: p.g.cfg.Presence.Active()}); err != nil {
			return
		}
	}
	if p.g.cfg.Events == nil {
		<-p.ctx.Done()
		return
	}
	sub := p.g.cfg.Events.Subscribe()
	defer sub.Close()
	for {
		select {
		case <-sub.Lagged():
			_ = p.sendEventPayload(dc, rtcproto.ControlMessage{Type: "lagged"})
			return
		default:
		}
		select {
		case <-sub.Lagged():
			continue
		case ev := <-sub.Events():
			if !p.matchesFilter(ev) {
				continue
			}
			if err := p.sendEventPayload(dc, ev); err != nil {
				return
			}
		case now, ok := <-active:
			if !ok {
				active = nil
				continue
			}
			if err := p.sendEventPayload(dc, rtcproto.ControlMessage{Type: "presence", Active: now}); err != nil {
				return
			}
		case <-sub.Done():
			return
		case <-p.ctx.Done():
			return
		}
	}
}

type boundedRecorder struct {
	header   http.Header
	status   int
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func newBoundedRecorder(limit int) *boundedRecorder {
	return &boundedRecorder{header: make(http.Header), status: http.StatusOK, limit: limit}
}

func (r *boundedRecorder) Header() http.Header { return r.header }
func (r *boundedRecorder) WriteHeader(code int) {
	r.status = code
}
func (r *boundedRecorder) Write(p []byte) (int, error) {
	if r.buf.Len()+len(p) > r.limit {
		r.overflow = true
		return 0, errors.New("response too large")
	}
	return r.buf.Write(p)
}

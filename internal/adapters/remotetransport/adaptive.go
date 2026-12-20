package remotetransport

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/rtcproto"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// DialerOptions customizes transport dialing (e.g. HTTP client or loopback ICE in tests).
type DialerOptions struct {
	HTTPClient      *http.Client
	IncludeLoopback bool
}

// Dialer implements remoteclient.Dialer.
type Dialer struct {
	Opts DialerOptions
}

func (d Dialer) Connect(ctx context.Context, profile remoteclient.ServerProfile, token string) (remoteclient.Backend, error) {
	at, err := newAdaptiveTransport(ctx, profile, token, d.Opts)
	if err != nil {
		return nil, err
	}
	return &Client{transport: at}, nil
}

// AdaptiveTransport manages auto/webrtc/http transport selection, signaling
// fallback (direct -> rendezvous), graceful HTTP+WS fallback, and reconnects.
type AdaptiveTransport struct {
	profile remoteclient.ServerProfile
	token   string
	opts    DialerOptions

	ctx    context.Context
	cancel context.CancelFunc
	events chan remoteclient.StreamEvent

	mu         sync.Mutex
	mode       remoteclient.TransportMode
	active     rawTransport
	subscribed domain.SessionID
	status     remoteclient.TransportStatus
	reconnSeq  uint64
}

func newAdaptiveTransport(ctx context.Context, profile remoteclient.ServerProfile, token string, opts DialerOptions) (*AdaptiveTransport, error) {
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	pctx, cancel := context.WithCancel(context.Background())
	a := &AdaptiveTransport{
		profile: profile,
		token:   token,
		opts:    opts,
		ctx:     pctx,
		cancel:  cancel,
		events:  make(chan remoteclient.StreamEvent, 256),
		mode:    profile.EffectiveTransport(),
		status: remoteclient.TransportStatus{
			Mode:   profile.EffectiveTransport(),
			Active: "connecting",
		},
	}
	if err := a.connect(ctx, a.mode, false); err != nil {
		cancel()
		return nil, err
	}
	return a, nil
}

func (a *AdaptiveTransport) sink(ev remoteclient.StreamEvent) {
	if ev.Status != nil {
		a.mu.Lock()
		st := *ev.Status
		st.Mode = a.mode
		a.status = st
		a.mu.Unlock()
		ev.Status = &st
	}
	select {
	case a.events <- ev:
	default:
		// Never block Pion/WS reader goroutines; signal a resync if full.
		select {
		case a.events <- remoteclient.StreamEvent{Lagged: true, ResyncRequired: true}:
		default:
		}
	}
}

func (a *AdaptiveTransport) connect(ctx context.Context, mode remoteclient.TransportMode, resync bool) error {
	a.mu.Lock()
	a.mode = mode
	a.reconnSeq++
	gen := a.reconnSeq
	prev := a.active
	a.active = nil
	sub := a.subscribed
	a.mu.Unlock()

	if prev != nil {
		_ = prev.Close()
	}

	var next rawTransport
	var err error
	switch mode {
	case remoteclient.TransportHTTP:
		if strings.TrimSpace(a.profile.URL) == "" {
			return errors.New("http transport requires server url")
		}
		next, err = newHTTPTransport(a.ctx, a.profile.URL, a.token, a.opts.HTTPClient, a.sink)
	case remoteclient.TransportWebRTC:
		next, err = a.dialWebRTCWithFallbackSignaling(ctx, gen)
	default: // TransportAuto
		wctx, wcancel := context.WithTimeout(ctx, a.profile.EffectiveWebRTCTimeout())
		next, err = a.dialWebRTCWithFallbackSignaling(wctx, gen)
		wcancel()
		if err != nil && strings.TrimSpace(a.profile.URL) != "" {
			httpTr, herr := newHTTPTransport(a.ctx, a.profile.URL, a.token, a.opts.HTTPClient, a.sink)
			if herr != nil {
				return fmt.Errorf("webrtc failed (%w) and http fallback failed (%w)", err, herr)
			}
			next, err = httpTr, nil
		}
	}
	if err != nil {
		return err
	}

	a.mu.Lock()
	if a.ctx.Err() != nil {
		a.mu.Unlock()
		_ = next.Close()
		return a.ctx.Err()
	}
	a.active = next
	st := next.Status()
	st.Mode = mode
	a.status = st
	a.mu.Unlock()

	if sub != "" {
		next.SetSubscribedSession(sub)
	}
	a.sink(remoteclient.StreamEvent{Status: &st, ResyncRequired: resync})
	return nil
}

func (a *AdaptiveTransport) dialWebRTCWithFallbackSignaling(ctx context.Context, gen uint64) (rawTransport, error) {
	sigMode := a.profile.EffectiveSignaling()
	attempts := make([]string, 0, 2)
	hasURL := strings.TrimSpace(a.profile.URL) != ""
	hasSig := strings.TrimSpace(a.profile.SignalingURL) != ""

	switch sigMode {
	case remoteclient.SignalingDirect:
		if hasURL {
			attempts = append(attempts, "direct")
		}
	case remoteclient.SignalingRendezvous:
		if hasSig {
			attempts = append(attempts, "rendezvous")
		}
	default: // SignalingAuto
		if hasURL {
			attempts = append(attempts, "direct")
		}
		if hasSig {
			attempts = append(attempts, "rendezvous")
		}
	}
	if len(attempts) == 0 {
		return nil, errors.New("no signaling path available for WebRTC")
	}

	var errs []error
	for _, attempt := range attempts {
		tr, err := dialWebRTC(ctx, dialWebRTCOptions{
			Profile:          a.profile,
			Token:            a.token,
			HTTPClient:       a.opts.HTTPClient,
			IncludeLoopback:  a.opts.IncludeLoopback,
			Sink:             a.sink,
			SignalingAttempt: attempt,
			OnDrop: func(dropErr error) {
				go a.handleWebRTCDrop(gen, dropErr)
			},
		})
		if err == nil {
			return tr, nil
		}
		errs = append(errs, fmt.Errorf("%s signaling: %w", attempt, err))
	}
	return nil, errors.Join(errs...)
}

func (a *AdaptiveTransport) handleWebRTCDrop(gen uint64, dropErr error) {
	a.mu.Lock()
	if a.ctx.Err() != nil || a.reconnSeq != gen {
		a.mu.Unlock()
		return
	}
	mode := a.mode
	st := a.status
	st.Connected = false
	st.Active = "reconnecting"
	if dropErr != nil {
		st.LastError = dropErr.Error()
	}
	a.status = st
	a.mu.Unlock()
	a.sink(remoteclient.StreamEvent{Status: &st})

	backoff := 500 * time.Millisecond
	for {
		if a.ctx.Err() != nil {
			return
		}
		rctx, cancel := context.WithTimeout(a.ctx, a.profile.EffectiveWebRTCTimeout()+5*time.Second)
		err := a.connect(rctx, mode, true)
		cancel()
		if err == nil {
			return
		}
		timer := time.NewTimer(backoff)
		select {
		case <-a.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(backoff*2, 10*time.Second)
	}
}

func (a *AdaptiveTransport) Do(ctx context.Context, req rtcproto.APIRequest) (rtcproto.APIResponse, error) {
	a.mu.Lock()
	tr := a.active
	a.mu.Unlock()
	if tr == nil {
		return rtcproto.APIResponse{}, errors.New("transport is not connected")
	}
	return tr.Do(ctx, req)
}

func (a *AdaptiveTransport) SetSubscribedSession(id domain.SessionID) {
	a.mu.Lock()
	a.subscribed = id
	tr := a.active
	a.mu.Unlock()
	if tr != nil {
		tr.SetSubscribedSession(id)
	}
}

func (a *AdaptiveTransport) Events() <-chan remoteclient.StreamEvent { return a.events }

func (a *AdaptiveTransport) Status() remoteclient.TransportStatus {
	a.mu.Lock()
	tr := a.active
	st := a.status
	mode := a.mode
	a.mu.Unlock()
	if tr != nil {
		st = tr.Status()
		st.Mode = mode
	}
	return st
}

func (a *AdaptiveTransport) SetTransportMode(ctx context.Context, mode remoteclient.TransportMode) error {
	if !mode.Valid() || mode == "" {
		return fmt.Errorf("invalid transport mode %q", mode)
	}
	return a.connect(ctx, mode, true)
}

func (a *AdaptiveTransport) Reconnect(ctx context.Context) error {
	a.mu.Lock()
	mode := a.mode
	a.mu.Unlock()
	return a.connect(ctx, mode, true)
}

func (a *AdaptiveTransport) Close() error {
	a.cancel()
	a.mu.Lock()
	tr := a.active
	a.active = nil
	a.mu.Unlock()
	if tr != nil {
		return tr.Close()
	}
	return nil
}

var _ remoteclient.Dialer = Dialer{}

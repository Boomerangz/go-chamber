package rtcsignal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// AnswerFunc accepts a decrypted SDP offer from a verified client and returns
// the server's SDP answer (type "answer" + gathered SDP).
type AnswerFunc func(ctx context.Context, offer SDPMessage) (SDPMessage, error)

// HostConfig configures the outbound rendezvous signaling loop on go-chamber.
type HostConfig struct {
	BaseURL string
	Secret  string
	Answer  AnswerFunc
	OnError func(error)
	Now     func() time.Time
}

// HostClient keeps an outbound WebSocket open to the rendezvous relay and
// answers authenticated encrypted WebRTC offers.
type HostClient struct {
	cfg     HostConfig
	roomID  string
	wsURL   string
	replays *ReplayCache
}

func NewHostClient(cfg HostConfig) (*HostClient, error) {
	if cfg.Secret == "" {
		return nil, ErrEmptySecret
	}
	if cfg.Answer == nil {
		return nil, errors.New("missing answer callback")
	}
	wsURL, err := buildHostWSURL(cfg.BaseURL, DeriveRoomID(cfg.Secret))
	if err != nil {
		return nil, err
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &HostClient{
		cfg:     cfg,
		roomID:  DeriveRoomID(cfg.Secret),
		wsURL:   wsURL,
		replays: NewReplayCache(2 * MaxClockSkew),
	}, nil
}

func buildHostWSURL(base, roomID string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid signaling URL %q", base)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported signaling URL scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/v1/rooms/" + roomID + "/host"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// Run connects and reconnects to the rendezvous relay until ctx is cancelled.
func (h *HostClient) Run(ctx context.Context) {
	backoff := 500 * time.Millisecond
	const maxBackoff = 15 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		err := h.serveOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil && h.cfg.OnError != nil {
			h.cfg.OnError(err)
		}
		if time.Since(start) > 10*time.Second {
			backoff = 500 * time.Millisecond
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (h *HostClient) serveOnce(ctx context.Context) error {
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	conn, resp, err := websocket.Dial(dctx, h.wsURL, nil)
	cancel()
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return err
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(maxRelayBodyBytes)

	var writeMu sync.Mutex
	writeEnv := func(env Envelope) {
		data, err := json.Marshal(env)
		if err != nil {
			return
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
		_ = conn.Write(wctx, websocket.MessageText, data)
		wcancel()
	}

	var wg sync.WaitGroup
	defer wg.Wait()

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var env Envelope
		if json.Unmarshal(data, &env) != nil || env.OfferID == "" {
			continue
		}
		wg.Add(1)
		go func(offerEnv Envelope) {
			defer wg.Done()
			h.handleOffer(ctx, offerEnv, writeEnv)
		}(env)
	}
}

func (h *HostClient) handleOffer(ctx context.Context, env Envelope, send func(Envelope)) {
	now := h.cfg.Now()
	msg, err := Open(h.cfg.Secret, h.roomID, RoleOffer, env.OfferID, env, now)
	if err != nil {
		send(Envelope{OfferID: env.OfferID, Error: "unauthorized offer"})
		return
	}
	if err := h.replays.Check(env.OfferID, now); err != nil {
		send(Envelope{OfferID: env.OfferID, Error: "replayed offer"})
		return
	}
	actx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	ans, err := h.cfg.Answer(actx, msg)
	if err != nil {
		send(Envelope{OfferID: env.OfferID, Error: err.Error()})
		return
	}
	ans.TS = h.cfg.Now().Unix()
	sealed, err := Seal(h.cfg.Secret, h.roomID, RoleAnswer, env.OfferID, ans)
	if err != nil {
		send(Envelope{OfferID: env.OfferID, Error: "seal failed"})
		return
	}
	send(sealed)
}

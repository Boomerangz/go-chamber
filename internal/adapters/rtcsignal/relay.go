package rtcsignal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	maxRelayBodyBytes = 128 << 10
	defaultOfferWait  = 15 * time.Second
	maxRoomInflight   = 32
)

// RelayConfig tunes the in-memory rendezvous relay.
type RelayConfig struct {
	OfferTimeout time.Duration
}

type hostConn struct {
	ws     *websocket.Conn
	sendCh chan Envelope
	done   chan struct{}
}

type room struct {
	host    *hostConn
	pending map[string]chan Envelope
}

// Relay is a stateless, zero-trust rendezvous broker that pairs encrypted SDP
// offers (HTTP POST) with an outbound-connected go-chamber host (WebSocket).
type Relay struct {
	offerTimeout time.Duration
	mu           sync.Mutex
	rooms        map[string]*room
}

func NewRelay(cfg RelayConfig) *Relay {
	timeout := cfg.OfferTimeout
	if timeout <= 0 {
		timeout = defaultOfferWait
	}
	return &Relay{
		offerTimeout: timeout,
		rooms:        make(map[string]*room),
	}
}

// Handler returns the HTTP handler serving /healthz, /v1/rooms/{roomID}/host,
// and /v1/rooms/{roomID}/offer.
func (r *Relay) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}` + "\n"))
	})
	mux.HandleFunc("GET /v1/rooms/{roomID}/host", r.handleHost)
	mux.HandleFunc("POST /v1/rooms/{roomID}/offer", r.handleOffer)
	return mux
}

func validRoomID(id string) bool {
	return len(id) >= 16 && len(id) <= 128 && !strings.ContainsAny(id, "/\\ \t\r\n")
}

func (r *Relay) handleHost(w http.ResponseWriter, req *http.Request) {
	roomID := req.PathValue("roomID")
	if !validRoomID(roomID) {
		http.Error(w, "invalid room id", http.StatusBadRequest)
		return
	}
	c, err := websocket.Accept(w, req, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	c.SetReadLimit(maxRelayBodyBytes)

	hc := &hostConn{
		ws:     c,
		sendCh: make(chan Envelope, maxRoomInflight),
		done:   make(chan struct{}),
	}

	var prev *hostConn
	r.mu.Lock()
	rm := r.rooms[roomID]
	if rm == nil {
		rm = &room{pending: make(map[string]chan Envelope)}
		r.rooms[roomID] = rm
	}
	prev = rm.host
	rm.host = hc
	r.mu.Unlock()

	if prev != nil {
		_ = prev.ws.Close(websocket.StatusGoingAway, "replaced by new host")
	}

	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()

	// Writer loop
	go func() {
		defer cancel()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case env := <-hc.sendCh:
				data, err := json.Marshal(env)
				if err != nil {
					continue
				}
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err = c.Write(wctx, websocket.MessageText, data)
				wcancel()
				if err != nil {
					return
				}
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
				err := c.Ping(pctx)
				pcancel()
				if err != nil {
					return
				}
			}
		}
	}()

	// Reader loop: answers coming back from the host.
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			break
		}
		var env Envelope
		if json.Unmarshal(data, &env) != nil || env.OfferID == "" {
			continue
		}
		r.mu.Lock()
		var waiter chan Envelope
		if cur := r.rooms[roomID]; cur != nil {
			waiter = cur.pending[env.OfferID]
			delete(cur.pending, env.OfferID)
		}
		r.mu.Unlock()
		if waiter != nil {
			select {
			case waiter <- env:
			default:
			}
		}
	}

	close(hc.done)
	_ = c.CloseNow()

	r.mu.Lock()
	if cur := r.rooms[roomID]; cur != nil && cur.host == hc {
		cur.host = nil
		for id, ch := range cur.pending {
			select {
			case ch <- Envelope{OfferID: id, Error: "host disconnected"}:
			default:
			}
			delete(cur.pending, id)
		}
		delete(r.rooms, roomID)
	}
	r.mu.Unlock()
}

func (r *Relay) handleOffer(w http.ResponseWriter, req *http.Request) {
	roomID := req.PathValue("roomID")
	if !validRoomID(roomID) {
		http.Error(w, "invalid room id", http.StatusBadRequest)
		return
	}
	var env Envelope
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxRelayBodyBytes)).Decode(&env); err != nil {
		http.Error(w, "invalid offer envelope", http.StatusBadRequest)
		return
	}
	if env.OfferID == "" || env.Nonce == "" || env.Ciphertext == "" {
		http.Error(w, "incomplete offer envelope", http.StatusBadRequest)
		return
	}

	waiter := make(chan Envelope, 1)
	r.mu.Lock()
	rm := r.rooms[roomID]
	if rm == nil || rm.host == nil {
		r.mu.Unlock()
		http.Error(w, "host offline", http.StatusServiceUnavailable)
		return
	}
	if len(rm.pending) >= maxRoomInflight {
		r.mu.Unlock()
		http.Error(w, "too many pending offers", http.StatusTooManyRequests)
		return
	}
	if _, dup := rm.pending[env.OfferID]; dup {
		r.mu.Unlock()
		http.Error(w, "duplicate offer id", http.StatusConflict)
		return
	}
	rm.pending[env.OfferID] = waiter
	host := rm.host
	r.mu.Unlock()

	cleanup := func() {
		r.mu.Lock()
		if cur := r.rooms[roomID]; cur != nil {
			delete(cur.pending, env.OfferID)
		}
		r.mu.Unlock()
	}

	select {
	case host.sendCh <- env:
	case <-host.done:
		cleanup()
		http.Error(w, "host offline", http.StatusServiceUnavailable)
		return
	default:
		cleanup()
		http.Error(w, "host queue full", http.StatusTooManyRequests)
		return
	}

	timer := time.NewTimer(r.offerTimeout)
	defer timer.Stop()
	select {
	case ans := <-waiter:
		if ans.Error != "" {
			status := http.StatusBadGateway
			if errors.Is(errors.New(ans.Error), nil) && strings.Contains(ans.Error, "offline") {
				status = http.StatusServiceUnavailable
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(ans)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(ans)
	case <-timer.C:
		cleanup()
		http.Error(w, "host answer timeout", http.StatusGatewayTimeout)
	case <-req.Context().Done():
		cleanup()
	}
}

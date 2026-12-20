package remotetransport

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/igorzygin/go-chamber/internal/adapters/rtcproto"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type httpTransport struct {
	baseURL string
	wsURL   string
	token   string
	hc      *http.Client
	sink    eventSink

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	status remoteclient.TransportStatus
}

func newHTTPTransport(parent context.Context, baseURL, token string, hc *http.Client, sink eventSink) (*httpTransport, error) {
	base := trimBaseURL(baseURL)
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid server URL %q", baseURL)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	default:
		return nil, fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/ws"
	ctx, cancel := context.WithCancel(parent)
	t := &httpTransport{
		baseURL: base,
		wsURL:   u.String(),
		token:   token,
		hc:      httpClientOrDefault(hc),
		sink:    sink,
		ctx:     ctx,
		cancel:  cancel,
		done:    make(chan struct{}),
		status: remoteclient.TransportStatus{
			Mode:     remoteclient.TransportHTTP,
			Active:   "http",
			Route:    "http",
			Protocol: "ws",
		},
	}
	go t.runWS()
	return t, nil
}

func (t *httpTransport) Do(ctx context.Context, req rtcproto.APIRequest) (rtcproto.APIResponse, error) {
	target := t.baseURL + req.Path
	if req.Query != "" {
		target += "?" + req.Query
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, target, bytes.NewReader(req.Body))
	if err != nil {
		return rtcproto.APIResponse{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+t.token)
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}
	start := time.Now()
	resp, err := t.hc.Do(httpReq)
	if err != nil {
		return rtcproto.APIResponse{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, rtcproto.MaxRespBytes+1))
	if err != nil {
		return rtcproto.APIResponse{}, err
	}
	if len(body) > rtcproto.MaxRespBytes {
		return rtcproto.APIResponse{}, rtcproto.ErrPayloadTooBig
	}
	t.mu.Lock()
	t.status.RTT = time.Since(start)
	t.mu.Unlock()
	headers := map[string]string{}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		headers["Content-Type"] = ct
	}
	return rtcproto.APIResponse{
		Status:  resp.StatusCode,
		Headers: headers,
		Body:    body,
	}, nil
}

func (t *httpTransport) SetSubscribedSession(domain.SessionID) {}

func (t *httpTransport) Status() remoteclient.TransportStatus {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

func (t *httpTransport) Close() error {
	t.cancel()
	<-t.done
	return nil
}

func (t *httpTransport) emitStatus(connected bool, active, lastErr string) {
	t.mu.Lock()
	t.status.Connected = connected
	t.status.Active = active
	t.status.LastError = lastErr
	st := t.status
	t.mu.Unlock()
	if t.sink != nil {
		t.sink(remoteclient.StreamEvent{Status: &st})
	}
}

func (t *httpTransport) runWS() {
	defer close(t.done)
	backoff := 300 * time.Millisecond
	const maxBackoff = 10 * time.Second
	connectedBefore := false

	for {
		if t.ctx.Err() != nil {
			t.emitStatus(false, "disconnected", "")
			return
		}
		err := t.dialAndRead(connectedBefore)
		if t.ctx.Err() != nil {
			t.emitStatus(false, "disconnected", "")
			return
		}
		if err == nil {
			connectedBefore = true
			backoff = 300 * time.Millisecond
		} else {
			t.emitStatus(false, "reconnecting", err.Error())
		}
		timer := time.NewTimer(backoff)
		select {
		case <-t.ctx.Done():
			timer.Stop()
			t.emitStatus(false, "disconnected", "")
			return
		case <-timer.C:
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (t *httpTransport) dialAndRead(resyncOnConnect bool) error {
	dctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
	hdr := http.Header{"Authorization": []string{"Bearer " + t.token}}
	conn, resp, err := websocket.Dial(dctx, t.wsURL, &websocket.DialOptions{
		HTTPClient: t.hc,
		HTTPHeader: hdr,
	})
	cancel()
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return err
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(rtcproto.MaxRespBytes)

	t.emitStatus(true, "http", "")
	if resyncOnConnect && t.sink != nil {
		t.sink(remoteclient.StreamEvent{ResyncRequired: true})
	}

	pingCtx, stopPing := context.WithCancel(t.ctx)
	defer stopPing()
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pingCtx.Done():
				return
			case <-ticker.C:
				start := time.Now()
				pctx, pcancel := context.WithTimeout(pingCtx, 6*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					_ = conn.CloseNow()
					return
				}
				t.mu.Lock()
				t.status.RTT = time.Since(start)
				st := t.status
				t.mu.Unlock()
				if t.sink != nil {
					t.sink(remoteclient.StreamEvent{Status: &st})
				}
			}
		}
	}()

	for {
		_, data, err := conn.Read(t.ctx)
		if err != nil {
			if t.ctx.Err() != nil {
				return nil
			}
			return err
		}
		if se, ok := decodeEventFrame(data); ok && t.sink != nil {
			t.sink(se)
		}
	}
}

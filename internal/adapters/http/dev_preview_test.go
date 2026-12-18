package httpapi_test

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestDevPreviewProxyLoopbackHeaderStrippingBridgeAndWebSocket(t *testing.T) {
	// Spin up a local loopback upstream server that inspects headers, serves HTML, redirects, and supports WebSocket echo.
	var sawAuth, sawCookie, sawTokenQuery string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization")
		sawCookie = r.Header.Get("Cookie")
		sawTokenQuery = r.URL.Query().Get("token")

		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			key := r.Header.Get("Sec-WebSocket-Key")
			h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
			accept := base64.StdEncoding.EncodeToString(h[:])
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", 500)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n")
			_ = rw.Flush()
			buf := make([]byte, 32)
			n, _ := rw.Read(buf)
			_, _ = conn.Write(buf[:n])
			return
		}
		if r.URL.Path == "/redirect" {
			w.Header().Set("Location", "/after")
			w.WriteHeader(http.StatusFound)
			return
		}
		if r.URL.Path == "/huge" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html><body>"+strings.Repeat("x", (4<<20)+128)+"</body></html>")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Set-Cookie", "upstream_leak=1")
		w.Header().Set("X-Frame-Options", "DENY")
		_, _ = io.WriteString(w, "<html><head><title>Dev</title></head><body><h1>Hello</h1></body></html>")
	}))
	defer upstream.Close()

	u, _ := url.Parse(upstream.URL)
	_, portStr, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(portStr)

	reg := app.NewDevPreviewRegistry(nil)
	srv := httptest.NewServer(httpapi.NewServer(httpapi.Config{Token: "secret-tok", DevPreview: reg}))
	defer srv.Close()

	// 1. Reject non-loopback host
	badReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/sessions/s1/dev-preview", strings.NewReader(`{"host":"169.254.169.254","port":80}`))
	badReq.Header.Set("Authorization", "Bearer secret-tok")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil || badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("non-loopback status = %v, err=%v", badResp, err)
	}
	_ = badResp.Body.Close()

	// 2. Register loopback dev preview with inspector enabled
	setBody := `{"host":"127.0.0.1","port":` + portStr + `,"path":"/","inspector":true}`
	setReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/sessions/s1/dev-preview", strings.NewReader(setBody))
	setReq.Header.Set("Authorization", "Bearer secret-tok")
	setResp, err := http.DefaultClient.Do(setReq)
	if err != nil || setResp.StatusCode != http.StatusOK {
		t.Fatalf("set status = %v, err=%v", setResp, err)
	}
	var setOut struct {
		Target app.DevPreviewTarget `json:"target"`
	}
	_ = json.NewDecoder(setResp.Body).Decode(&setOut)
	_ = setResp.Body.Close()
	if setOut.Target.Port != port || setOut.Target.Nonce == "" {
		t.Fatalf("unexpected target: %+v", setOut.Target)
	}

	// 3. GET target returns it
	getReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/sessions/s1/dev-preview", nil)
	getReq.Header.Set("Authorization", "Bearer secret-tok")
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("get status = %v, err=%v", getResp, err)
	}
	_ = getResp.Body.Close()

	// 4. Proxy HTML request strips Authorization, Cookie, token query, Set-Cookie, X-Frame-Options, and injects bridge
	proxyReq, _ := http.NewRequest(http.MethodGet, srv.URL+setOut.Target.ProxyURL, nil)
	proxyReq.Header.Set("Authorization", "Bearer secret-tok")
	proxyReq.Header.Set("Cookie", "gc_token=secret-tok")
	proxyResp, err := http.DefaultClient.Do(proxyReq)
	if err != nil || proxyResp.StatusCode != http.StatusOK {
		t.Fatalf("proxy status = %v, err=%v", proxyResp, err)
	}
	htmlBytes, _ := io.ReadAll(proxyResp.Body)
	_ = proxyResp.Body.Close()
	if sawAuth != "" || sawCookie != "" || sawTokenQuery != "" {
		t.Fatalf("leaked auth to upstream: auth=%q cookie=%q token=%q", sawAuth, sawCookie, sawTokenQuery)
	}
	if proxyResp.Header.Get("Set-Cookie") != "" || proxyResp.Header.Get("X-Frame-Options") != "" {
		t.Fatalf("unexpected headers: Set-Cookie=%q XFO=%q", proxyResp.Header.Get("Set-Cookie"), proxyResp.Header.Get("X-Frame-Options"))
	}
	if !strings.Contains(string(htmlBytes), `data-chamber-preview-bridge="1"`) || !strings.Contains(string(htmlBytes), setOut.Target.Nonce) {
		t.Fatalf("bridge script not injected: %s", string(htmlBytes))
	}

	// 4b. Huge (>4 MiB) HTML response streams intact without truncation
	hugeReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/preview-proxy/"+setOut.Target.ID+"/huge", nil)
	hugeReq.Header.Set("Authorization", "Bearer secret-tok")
	hugeResp, err := http.DefaultClient.Do(hugeReq)
	if err != nil || hugeResp.StatusCode != http.StatusOK {
		t.Fatalf("huge status = %v, err=%v", hugeResp, err)
	}
	hugeBytes, err := io.ReadAll(hugeResp.Body)
	_ = hugeResp.Body.Close()
	if err != nil || len(hugeBytes) != len("<html><body>")+((4<<20)+128)+len("</body></html>") || strings.Contains(string(hugeBytes), "data-chamber-preview-bridge") {
		t.Fatalf("huge response len=%d err=%v", len(hugeBytes), err)
	}

	// 5. Redirect Location is rewritten under proxy prefix
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	redReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/preview-proxy/"+setOut.Target.ID+"/redirect", nil)
	redReq.Header.Set("Authorization", "Bearer secret-tok")
	redResp, err := noFollow.Do(redReq)
	if err != nil || redResp.StatusCode != http.StatusFound {
		t.Fatalf("redirect status = %v, err=%v", redResp, err)
	}
	if loc := redResp.Header.Get("Location"); loc != "/api/preview-proxy/"+setOut.Target.ID+"/after" {
		t.Fatalf("rewritten Location = %q", loc)
	}
	_ = redResp.Body.Close()

	// 6. WebSocket upgrade proxies cleanly without leaking auth headers
	srvURL, _ := url.Parse(srv.URL)
	conn, err := net.Dial("tcp", srvURL.Host)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = io.WriteString(conn, "GET /api/preview-proxy/"+setOut.Target.ID+"/hmr HTTP/1.1\r\nHost: "+srvURL.Host+"\r\nAuthorization: Bearer secret-tok\r\nCookie: gc_token=secret-tok\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		t.Fatalf("ws upgrade status = %q, err=%v", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	_, _ = io.WriteString(conn, "ping-hmr")
	echo := make([]byte, 8)
	if _, err := io.ReadFull(br, echo); err != nil || string(echo) != "ping-hmr" {
		t.Fatalf("ws echo = %q, err=%v", string(echo), err)
	}
	if sawAuth != "" || sawCookie != "" {
		t.Fatalf("ws leaked auth: auth=%q cookie=%q", sawAuth, sawCookie)
	}

	// 7. Delete removes target and proxy returns 404
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/api/sessions/s1/dev-preview", nil)
	delReq.Header.Set("Authorization", "Bearer secret-tok")
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %v, err=%v", delResp, err)
	}
	_ = delResp.Body.Close()

	goneReq, _ := http.NewRequest(http.MethodGet, srv.URL+setOut.Target.ProxyURL, nil)
	goneReq.Header.Set("Authorization", "Bearer secret-tok")
	goneResp, err := http.DefaultClient.Do(goneReq)
	if err != nil || goneResp.StatusCode != http.StatusNotFound {
		t.Fatalf("after delete proxy status = %v, err=%v", goneResp, err)
	}
	_ = goneResp.Body.Close()

	// Silence unused domain import if needed
	_ = domain.SessionID("")
}

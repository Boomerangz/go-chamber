package httpapi

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func shortLimits(t *testing.T) {
	t.Helper()
	read, write := bodyReadTimeout, responseWriteTimeout
	bodyReadTimeout, responseWriteTimeout = 200*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { bodyReadTimeout, responseWriteTimeout = read, write })
}

// A client that sends headers and then trickles, or never sends, its body
// must not hold a connection and a handler forever (slowloris).
func TestBoundedDropsASlowBody(t *testing.T) {
	shortLimits(t)
	ts := httptest.NewServer(Bounded(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "slow", http.StatusRequestTimeout)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})))
	defer ts.Close()
	conn, err := net.Dial("tcp", ts.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = fmt.Fprintf(conn, "POST /oauth/token HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\nab")
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatal("server still waiting on the body")
		}
		return // closed: fine
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		t.Fatal("handler got a body it never received")
	}
}

func TestBoundedCapsPublicBodies(t *testing.T) {
	var got error
	h := Bounded(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, got = io.ReadAll(r.Body)
	}))
	for path, size := range map[string]int{"/oauth/register": 65 << 10, "/.well-known/x": 65 << 10, "/api/mcp": 5 << 20} {
		got = nil
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", path, strings.NewReader(strings.Repeat("x", size))))
		var tooBig *http.MaxBytesError
		if !errors.As(got, &tooBig) {
			t.Fatalf("%s: %d bytes read with err %v", path, size, got)
		}
	}
	got = nil
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/oauth/register", strings.NewReader(`{"client_name":"x"}`)))
	if got != nil {
		t.Fatalf("small body: %v", got)
	}
}

// MCP holds calls (wait) and event streams open far longer than any
// deadline; once its body is in, nothing may cut it short.
func TestBoundedLeavesLongMCPCallsAlone(t *testing.T) {
	shortLimits(t)
	ts := httptest.NewServer(Bounded(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		select {
		case <-r.Context().Done():
			return
		case <-time.After(4 * bodyReadTimeout):
		}
		_, _ = io.WriteString(w, "done")
	})))
	defer ts.Close()
	for _, method := range []string{"GET", "POST"} {
		var body io.Reader
		if method == "POST" {
			body = strings.NewReader(`{"method":"tools/call"}`)
		}
		req, _ := http.NewRequest(method, ts.URL+"/api/mcp", body)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || string(got) != "done" {
			t.Fatalf("%s: body %q, err %v", method, got, err)
		}
	}
}

func TestBoundedCutsAResponseWrittenTooLate(t *testing.T) {
	shortLimits(t)
	ts := httptest.NewServer(Bounded(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * responseWriteTimeout)
		_, _ = io.WriteString(w, strings.Repeat("x", 1<<20))
	})))
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/api/sessions")
	if err == nil {
		_, err = io.ReadAll(resp.Body)
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("response written past the deadline arrived")
	}
}

package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/dsx/internal/app"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestDevPreviewProxyOpaqueOriginCapabilityAuth(t *testing.T) {
	reg := app.NewDevPreviewRegistry(nil)
	h := NewServer(Config{
		Token:      testToken,
		Static:     fstest.MapFS{},
		DevPreview: reg,
	})

	// Unknown capability ID without cookie is rejected with 404 (not bypassed to other API routes).
	req := httptest.NewRequest(http.MethodPost, "/api/preview-proxy/nonexistent/submit", nil)
	req.Header.Set("Origin", "null")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown targetId status = %d, want 404", rec.Code)
	}

	// Regular API route still rejects missing cookie (401) and opaque Origin: null POST (403).
	apiReq := httptest.NewRequest(http.MethodPost, "/api/sessions", nil)
	apiReq.Header.Set("Origin", "null")
	apiRec := httptest.NewRecorder()
	h.ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusForbidden {
		t.Fatalf("regular API POST with Origin: null status = %d, want 403", apiRec.Code)
	}
	getReq := httptest.NewRequest(http.MethodGet, "/api/sessions", nil)
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusUnauthorized {
		t.Fatalf("regular API GET without cookie status = %d, want 401", getRec.Code)
	}

	// Valid registered targetId without cookie and with Origin: null passes through
	// and overrides any upstream Referrer-Policy with a single no-referrer header.
	target, err := reg.Set(context.Background(), "s1", app.DevPreviewInput{
		Host: "127.0.0.1",
		Port: 5173,
		Path: "/",
	})
	if err != nil {
		t.Fatalf("register preview target: %v", err)
	}
	origTransport := sharedLoopbackProxyClient
	sharedLoopbackProxyClient = roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header: http.Header{
				"Content-Type":    []string{"text/plain"},
				"Referrer-Policy": []string{"unsafe-url"},
			},
			Body: io.NopCloser(strings.NewReader("ok")),
		}, nil
	})
	t.Cleanup(func() { sharedLoopbackProxyClient = origTransport })

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		pReq := httptest.NewRequest(method, "/api/preview-proxy/"+target.ID+"/submit", nil)
		pReq.Header.Set("Origin", "null")
		pRec := httptest.NewRecorder()
		h.ServeHTTP(pRec, pReq)
		if pRec.Code != http.StatusOK {
			t.Fatalf("%s valid targetId status = %d, want 200 (body=%s)", method, pRec.Code, pRec.Body.String())
		}
		policies := pRec.Header().Values("Referrer-Policy")
		if len(policies) != 1 || policies[0] != "no-referrer" {
			t.Fatalf("%s Referrer-Policy = %v, want [no-referrer]", method, policies)
		}
	}
}

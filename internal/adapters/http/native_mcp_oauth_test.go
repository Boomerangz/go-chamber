package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/dsx/internal/app/nativecore"
	"github.com/igorzygin/dsx/internal/domain"
)

type fakeMCPOAuth struct {
	authURL string
	err     error
}

func (f *fakeMCPOAuth) StartAuth(_ context.Context, _, _, _, _, _ string) (string, error) {
	return f.authURL, f.err
}

func (f *fakeMCPOAuth) HandleCallback(_ context.Context, _, _, _ string) error {
	return f.err
}

func (f *fakeMCPOAuth) Disconnect(_ context.Context, _ string) error {
	return f.err
}

func (f *fakeMCPOAuth) ConnectedKeys(_ context.Context) (map[string]bool, error) {
	return map[string]bool{}, nil
}

type fakeNativeMCPRepo struct {
	servers []nativecore.NativeMCPEntry
}

func (r *fakeNativeMCPRepo) ListNativeMCP(_ context.Context, _ string) ([]nativecore.NativeMCPEntry, error) {
	return r.servers, nil
}
func (r *fakeNativeMCPRepo) SaveNativeMCP(_ context.Context, _ string, _ nativecore.NativeMCPEntry) error {
	return nil
}
func (r *fakeNativeMCPRepo) DeleteNativeMCP(_ context.Context, _, _ string) error {
	return nil
}

func newNativeMCPOAuthServer(oauth MCPOAuthService) http.Handler {
	repo := &fakeNativeMCPRepo{
		servers: []nativecore.NativeMCPEntry{
			{
				MCPConnection: domain.MCPConnection{Name: "srv", URL: "https://mcp.example.com"},
				Scope:         "personal",
				Enabled:       true,
			},
		},
	}
	settings := nativecore.NewNativeMCPSettings(repo, nil, func(_ context.Context, d string) (string, error) {
		return d, nil
	}, nil)
	return NewServer(Config{
		Token:          testToken,
		Static:         fstest.MapFS{},
		NativeMCP:      settings,
		NativeMCPOAuth: oauth,
	})
}

func TestNativeMCPOAuthStartBodyValidation(t *testing.T) {
	h := newNativeMCPOAuthServer(&fakeMCPOAuth{authURL: "https://auth.example.com/authorize"})

	// Empty body is allowed (all fields optional).
	rec := do(h, authed(http.MethodPost, "/api/native/mcp/srv/oauth/start", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("empty body status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// Malformed JSON must be rejected with 400.
	rec = do(h, authed(http.MethodPost, "/api/native/mcp/srv/oauth/start", "{invalid"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid json status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}

	// Oversized body must be rejected with 400.
	big := `{"clientId":"` + strings.Repeat("a", (1<<20)+128) + `"}`
	rec = do(h, authed(http.MethodPost, "/api/native/mcp/srv/oauth/start", big))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized json status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestNativeMCPOAuthCallbackHidesInternalError(t *testing.T) {
	h := newNativeMCPOAuthServer(&fakeMCPOAuth{err: errors.New("sqlite: /secret/path/tokens.db locked")})

	req := httptest.NewRequest(http.MethodGet, "/api/native/mcp/srv/oauth/callback?state=s&code=c", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "/secret/path") || strings.Contains(rec.Body.String(), "sqlite") {
		t.Fatalf("callback leaked internal error: %s", rec.Body.String())
	}
}

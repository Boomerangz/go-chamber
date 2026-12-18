package mcpclient

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type memOAuthRepo struct {
	mu     sync.Mutex
	tokens map[string]extensions.MCPOAuthToken
}

func (m *memOAuthRepo) GetMCPOAuthToken(_ context.Context, key string) (*extensions.MCPOAuthToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tokens[key]
	if !ok {
		return nil, nil
	}
	cp := t
	return &cp, nil
}
func (m *memOAuthRepo) SaveMCPOAuthToken(_ context.Context, tok extensions.MCPOAuthToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tokens == nil {
		m.tokens = map[string]extensions.MCPOAuthToken{}
	}
	m.tokens[tok.ServerKey] = tok
	return nil
}
func (m *memOAuthRepo) DeleteMCPOAuthToken(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.tokens, key)
	return nil
}
func (m *memOAuthRepo) ListMCPOAuthKeys(_ context.Context) (map[string]bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]bool{}
	for k := range m.tokens {
		out[k] = true
	}
	return out, nil
}

func TestMCPOAuthDiscoveryPKCEDCRRefreshAndSSRF(t *testing.T) {
	ctx := t.Context()

	// 1. SSRF guard blocks loopback by default and always blocks metadata/private IPs
	strictMgr := NewOAuthManager(&memOAuthRepo{}).WithAllowLoopback(false)
	if _, err := strictMgr.StartAuth(ctx, "s", "http://127.0.0.1:9999/mcp", "http://localhost/cb", "", ""); !errors.Is(err, ErrMCPOAuth) {
		t.Fatalf("expected HTTP rejected without allowLoopback, got %v", err)
	}
	if _, err := strictMgr.safeDialContext(ctx, "tcp", "169.254.169.254:443"); !errors.Is(err, ErrMCPOAuthSSRF) {
		t.Fatalf("expected metadata IP SSRF block, got %v", err)
	}
	if _, err := strictMgr.safeDialContext(ctx, "tcp", "10.0.0.1:443"); !errors.Is(err, ErrMCPOAuthSSRF) {
		t.Fatalf("expected private IP SSRF block, got %v", err)
	}
	if _, err := strictMgr.safeDialContext(ctx, "tcp", "100.64.0.1:443"); !errors.Is(err, ErrMCPOAuthSSRF) {
		t.Fatalf("expected CGNAT IP SSRF block, got %v", err)
	}
	if _, err := strictMgr.safeDialContext(ctx, "tcp", "198.18.0.1:443"); !errors.Is(err, ErrMCPOAuthSSRF) {
		t.Fatalf("expected reserved benchmark IP SSRF block, got %v", err)
	}

	// 2. Full mock OAuth 2.0 (RFC 9728 + RFC 8414 + DCR + PKCE S256 + refresh) + protected MCP server
	var mu sync.Mutex
	var expectedChallenge string
	var currentToken = "tok-initial"
	var refreshCount int

	mcpSrv := sdk.NewServer(&sdk.Implementation{Name: "oauth-mcp", Version: "1"}, nil)
	sdk.AddTool(mcpSrv, &sdk.Tool{Name: "ping", Description: "ping"}, func(_ context.Context, _ *sdk.CallToolRequest, _ map[string]any) (*sdk.CallToolResult, any, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "pong-oauth"}}}, nil, nil
	})
	mcpHandler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return mcpSrv }, nil)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp":
			_ = json.NewEncoder(w).Encode(map[string]any{"authorization_servers": []string{srv.URL}})
		case "/.well-known/oauth-authorization-server":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/authorize",
				"token_endpoint":         srv.URL + "/token",
				"registration_endpoint":  srv.URL + "/register",
			})
		case "/register":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "dcr-client-1"})
		case "/token":
			_ = r.ParseForm()
			grant := r.FormValue("grant_type")
			if grant == "authorization_code" {
				verifier := r.FormValue("code_verifier")
				sum := sha256.Sum256([]byte(verifier))
				gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
				mu.Lock()
				want := expectedChallenge
				mu.Unlock()
				if gotChallenge != want || r.FormValue("client_id") != "dcr-client-1" {
					http.Error(w, "invalid pkce", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "tok-initial",
					"refresh_token": "ref-1",
					"token_type":    "Bearer",
					"expires_in":    3600,
				})
				return
			}
			if grant == "refresh_token" && r.FormValue("refresh_token") == "ref-1" {
				mu.Lock()
				refreshCount++
				currentToken = "tok-refreshed"
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "tok-refreshed",
					"refresh_token": "ref-2",
					"token_type":    "Bearer",
					"expires_in":    3600,
				})
				return
			}
			http.Error(w, "unsupported grant", http.StatusBadRequest)
		case "/mcp":
			mu.Lock()
			wantTok := currentToken
			mu.Unlock()
			if r.Header.Get("Authorization") != "Bearer "+wantTok {
				w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+srv.URL+`/.well-known/oauth-protected-resource"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			mcpHandler.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	repo := &memOAuthRepo{}
	mgr := NewOAuthManager(repo).WithAllowLoopback(true)
	mcpURL := srv.URL + "/mcp"

	authURLStr, err := mgr.StartAuth(ctx, "remote", mcpURL, "http://127.0.0.1/cb", "", "mcp:tools")
	if err != nil {
		t.Fatalf("StartAuth: %v", err)
	}
	au, _ := url.Parse(authURLStr)
	state := au.Query().Get("state")
	mu.Lock()
	expectedChallenge = au.Query().Get("code_challenge")
	mu.Unlock()
	if au.Query().Get("code_challenge_method") != "S256" || au.Query().Get("client_id") != "dcr-client-1" {
		t.Fatalf("unexpected authorize URL: %s", authURLStr)
	}

	// Bad state rejected
	if err := mgr.HandleCallback(ctx, "remote", "wrong-state", "code-1"); !errors.Is(err, ErrMCPOAuthState) {
		t.Fatalf("bad state err = %v", err)
	}
	// Valid callback exchanges PKCE code and stores token
	if err := mgr.HandleCallback(ctx, "remote", state, "code-1"); err != nil {
		t.Fatalf("HandleCallback: %v", err)
	}
	keys, _ := mgr.ConnectedKeys(ctx)
	if !keys[ServerKey(mcpURL)] {
		t.Fatal("expected server key in ConnectedKeys")
	}

	// Force token expiry -> EnsureAccessToken refreshes cleanly
	tok, _ := repo.GetMCPOAuthToken(ctx, ServerKey(mcpURL))
	tok.ExpiresAt = time.Now().Add(-time.Minute)
	_ = repo.SaveMCPOAuthToken(ctx, *tok)
	// Also rotate server expectation so only refreshed token works
	mu.Lock()
	currentToken = "tok-refreshed"
	mu.Unlock()

	tools, err := ConnectWithOAuth(ctx, providerBaseTools{}, []Config{{Name: "remote", URL: mcpURL}}, t.TempDir(), mgr)
	if err != nil {
		t.Fatalf("ConnectWithOAuth: %v", err)
	}
	defer func() { _ = tools.Close() }()

	if len(tools.definitions) != 1 || tools.definitions[0].Name != "mcp_remote_ping" {
		t.Fatalf("unexpected tools: %+v", tools.definitions)
	}
	out, err := tools.Execute(ctx, domain.ModelToolCall{Name: "mcp_remote_ping", Arguments: json.RawMessage(`{}`)})
	if err != nil || !strings.Contains(out, "pong-oauth") {
		t.Fatalf("Execute = (%q, %v)", out, err)
	}
	mu.Lock()
	rc := refreshCount
	mu.Unlock()
	if rc != 1 {
		t.Fatalf("expected 1 refresh, got %d", rc)
	}

	if err := mgr.Disconnect(ctx, mcpURL); err != nil {
		t.Fatal(err)
	}
	keys, _ = mgr.ConnectedKeys(ctx)
	if keys[ServerKey(mcpURL)] {
		t.Fatal("expected disconnected server key removed")
	}

	// 3. Test 401 retry refresh in headerTransport and manual client_id flow + error cases
	_ = repo.SaveMCPOAuthToken(ctx, extensions.MCPOAuthToken{
		ServerKey:     ServerKey(mcpURL),
		ServerURL:     mcpURL,
		ClientID:      "dcr-client-1",
		TokenEndpoint: srv.URL + "/token",
		AccessToken:   "tok-stale",
		RefreshToken:  "ref-1",
		ExpiresAt:     time.Now().Add(time.Hour),
	})
	req401, _ := http.NewRequestWithContext(ctx, http.MethodGet, mcpURL, nil)
	// First request sends tok-stale -> 401 -> headerTransport refreshes to tok-refreshed and retries
	tr := headerTransport{oauth: mgr, serverURL: mcpURL}
	resp401, err := tr.RoundTrip(req401)
	if err != nil {
		t.Fatalf("401 retry RoundTrip err = %v", err)
	}
	_ = resp401.Body.Close()
	if resp401.StatusCode == http.StatusUnauthorized {
		t.Fatal("expected 401 retry with refreshed token to avoid 401")
	}

	if _, err := mgr.StartAuth(ctx, "remote", mcpURL, "http://127.0.0.1/cb", "manual-cid", ""); err != nil {
		t.Fatalf("manual client_id StartAuth: %v", err)
	}
	if _, err := mgr.validateURL("ftp://example.com"); !errors.Is(err, ErrMCPOAuth) {
		t.Fatalf("expected ftp scheme error, got %v", err)
	}
	if err := mgr.HandleCallback(ctx, "remote", "", ""); !errors.Is(err, ErrMCPOAuthState) {
		t.Fatalf("expected missing state/code error, got %v", err)
	}

	// Edge cases: strict loopback block, malformed addr, nil repo, missing refresh token, discovery failure, no DCR endpoint
	if _, err := strictMgr.safeDialContext(ctx, "tcp", "127.0.0.1:443"); !errors.Is(err, ErrMCPOAuthSSRF) {
		t.Fatalf("expected strict loopback SSRF block, got %v", err)
	}
	if _, err := strictMgr.safeDialContext(ctx, "tcp", "not-host-port"); !errors.Is(err, ErrMCPOAuthSSRF) {
		t.Fatalf("expected malformed addr SSRF error, got %v", err)
	}
	if _, err := strictMgr.safeDialContext(ctx, "tcp", "localhost:443"); !errors.Is(err, ErrMCPOAuthSSRF) {
		t.Fatalf("expected localhost lookup SSRF block, got %v", err)
	}
	if _, err := strictMgr.validateURL("https://example.com"); err != nil {
		t.Fatalf("valid https rejected: %v", err)
	}
	if !isLoopbackHostname("localhost") || !isLoopbackHostname("127.0.0.1") || isLoopbackHostname("example.com") {
		t.Fatal("unexpected isLoopbackHostname result")
	}
	nilMgr := NewOAuthManager(nil)
	if tok, err := nilMgr.EnsureAccessToken(ctx, mcpURL, false); err != nil || tok != "" {
		t.Fatalf("nil repo EnsureAccessToken = (%q, %v)", tok, err)
	}
	if err := nilMgr.Disconnect(ctx, mcpURL); err != nil {
		t.Fatal(err)
	}
	if k, err := nilMgr.ConnectedKeys(ctx); err != nil || len(k) != 0 {
		t.Fatalf("nil repo ConnectedKeys = (%+v, %v)", k, err)
	}
	_ = repo.SaveMCPOAuthToken(ctx, extensions.MCPOAuthToken{ServerKey: ServerKey(mcpURL), AccessToken: "only-acc"})
	if _, err := mgr.EnsureAccessToken(ctx, mcpURL, true); !errors.Is(err, ErrMCPOAuth) {
		t.Fatalf("expected error on forceRefresh without refresh_token, got %v", err)
	}
	noMetaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/oauth-authorization-server" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"authorization_endpoint": "https://auth.example.test/auth",
				"token_endpoint":         "https://auth.example.test/token",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer noMetaSrv.Close()
	if _, err := mgr.StartAuth(ctx, "x", noMetaSrv.URL+"/mcp", "http://127.0.0.1/cb", "", ""); !errors.Is(err, ErrMCPOAuth) {
		t.Fatalf("expected missing DCR error, got %v", err)
	}
	emptySrv := httptest.NewServer(http.NotFoundHandler())
	defer emptySrv.Close()
	if _, err := mgr.StartAuth(ctx, "x", emptySrv.URL+"/mcp", "http://127.0.0.1/cb", "cid", ""); !errors.Is(err, ErrMCPOAuth) {
		t.Fatalf("expected discovery failure, got %v", err)
	}
}

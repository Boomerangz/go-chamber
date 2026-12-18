package mcpclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
)

var (
	ErrMCPOAuth       = errors.New("MCP OAuth error")
	ErrMCPOAuthSSRF   = errors.New("MCP OAuth blocked non-public address")
	ErrMCPOAuthState  = errors.New("MCP OAuth state is missing or expired")
	oauthStateTTL     = 10 * time.Minute
	maxDiscoveryBytes = int64(256 << 10)
	reservedOAuthNets = []netip.Prefix{
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
	}
	globalOAuthIPv6 = netip.MustParsePrefix("2000::/3")
)

type OAuthManager struct {
	repo          extensions.MCPOAuthTokenRepo
	allowLoopback bool
	client        *http.Client
	mu            sync.Mutex
	pending       map[string]pendingOAuthFlow
	refreshMu     sync.Mutex
}

type pendingOAuthFlow struct {
	serverKey     string
	serverName    string
	serverURL     string
	clientID      string
	tokenEndpoint string
	redirectURI   string
	codeVerifier  string
	expiresAt     time.Time
}

func NewOAuthManager(repo extensions.MCPOAuthTokenRepo) *OAuthManager {
	m := &OAuthManager{
		repo:          repo,
		allowLoopback: os.Getenv("GO_CHAMBER_MCP_OAUTH_ALLOW_LOOPBACK") == "1",
		pending:       map[string]pendingOAuthFlow{},
	}
	m.client = &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext:           m.safeDialContext,
			ResponseHeaderTimeout: 15 * time.Second,
			IdleConnTimeout:       30 * time.Second,
			MaxIdleConns:          16,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return m
}

// WithAllowLoopback permits 127.0.0.1/::1 in tests and local E2E fixtures while
// still blocking RFC1918 private LAN, CGNAT, and cloud metadata addresses.
func (m *OAuthManager) WithAllowLoopback(allow bool) *OAuthManager {
	m.allowLoopback = allow
	return m
}

// ServerKey returns the stable key under which OAuth tokens are stored for an MCP server.
func ServerKey(serverURL string) string {
	return strings.TrimRight(strings.TrimSpace(serverURL), "/")
}

func (m *OAuthManager) httpClient() *http.Client {
	return m.client
}

func (m *OAuthManager) safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMCPOAuthSSRF, err)
	}
	checkIP := func(ip net.IP) error {
		parsed, ok := netip.AddrFromSlice(ip)
		if !ok {
			return fmt.Errorf("%w: invalid IP", ErrMCPOAuthSSRF)
		}
		parsed = parsed.Unmap()
		if parsed.IsLoopback() {
			if m.allowLoopback {
				return nil
			}
			return fmt.Errorf("%w: loopback %s", ErrMCPOAuthSSRF, parsed.String())
		}
		if !parsed.IsGlobalUnicast() || parsed.IsPrivate() || parsed.IsLinkLocalUnicast() || parsed.IsLinkLocalMulticast() || parsed.IsMulticast() || parsed.IsUnspecified() {
			return fmt.Errorf("%w: %s", ErrMCPOAuthSSRF, parsed.String())
		}
		if parsed.Is6() && !globalOAuthIPv6.Contains(parsed) {
			return fmt.Errorf("%w: %s", ErrMCPOAuthSSRF, parsed.String())
		}
		for _, prefix := range reservedOAuthNets {
			if prefix.Contains(parsed) {
				return fmt.Errorf("%w: reserved %s", ErrMCPOAuthSSRF, parsed.String())
			}
		}
		return nil
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	if ip := net.ParseIP(strings.TrimPrefix(strings.TrimSuffix(host, "]"), "[")); ip != nil {
		if err := checkIP(ip); err != nil {
			return nil, err
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, fmt.Errorf("%w: resolve %q failed", ErrMCPOAuthSSRF, host)
	}
	for _, a := range addrs {
		if err := checkIP(a.IP); err != nil {
			return nil, err
		}
	}
	return dialer.DialContext(ctx, network, net.JoinHostPort(addrs[0].IP.String(), port))
}

func (m *OAuthManager) validateURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%w: invalid URL %q", ErrMCPOAuth, raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u, nil
	case "http":
		if m.allowLoopback && isLoopbackHostname(u.Hostname()) {
			return u, nil
		}
		return nil, fmt.Errorf("%w: HTTPS is required for OAuth endpoints", ErrMCPOAuth)
	default:
		return nil, fmt.Errorf("%w: unsupported URL scheme %q", ErrMCPOAuth, u.Scheme)
	}
}

func isLoopbackHostname(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

type authServerMetadata struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	RegistrationEndpoint  string `json:"registration_endpoint"`
}

func (m *OAuthManager) discover(ctx context.Context, serverURL string) (authServerMetadata, error) {
	base, err := m.validateURL(serverURL)
	if err != nil {
		return authServerMetadata{}, err
	}
	client := m.httpClient()
	origin := base.Scheme + "://" + base.Host

	// 1. RFC 9728 Protected Resource Metadata
	authOrigin := origin
	prmCandidates := []string{origin + "/.well-known/oauth-protected-resource"}
	if p := strings.TrimRight(base.Path, "/"); p != "" && p != "/" {
		prmCandidates = append([]string{origin + "/.well-known/oauth-protected-resource" + p}, prmCandidates...)
	}
	for _, prmURL := range prmCandidates {
		var prm struct {
			AuthorizationServers []string `json:"authorization_servers"`
		}
		if m.fetchJSON(ctx, client, prmURL, &prm) == nil && len(prm.AuthorizationServers) > 0 {
			authOrigin = strings.TrimRight(prm.AuthorizationServers[0], "/")
			break
		}
	}

	// 2. RFC 8414 Authorization Server Metadata (with OIDC fallback)
	authURL, err := m.validateURL(authOrigin)
	if err != nil {
		return authServerMetadata{}, err
	}
	asBase := authURL.Scheme + "://" + authURL.Host
	asPath := strings.TrimRight(authURL.Path, "/")
	candidates := []string{
		asBase + "/.well-known/oauth-authorization-server" + asPath,
		asBase + "/.well-known/openid-configuration" + asPath,
	}
	if asPath != "" {
		candidates = append(candidates, asBase+asPath+"/.well-known/oauth-authorization-server")
	}
	for _, u := range candidates {
		var meta authServerMetadata
		if m.fetchJSON(ctx, client, u, &meta) == nil && meta.AuthorizationEndpoint != "" && meta.TokenEndpoint != "" {
			if _, err := m.validateURL(meta.AuthorizationEndpoint); err != nil {
				return authServerMetadata{}, err
			}
			if _, err := m.validateURL(meta.TokenEndpoint); err != nil {
				return authServerMetadata{}, err
			}
			if meta.RegistrationEndpoint != "" {
				if _, err := m.validateURL(meta.RegistrationEndpoint); err != nil {
					return authServerMetadata{}, err
				}
			}
			return meta, nil
		}
	}
	return authServerMetadata{}, fmt.Errorf("%w: could not discover OAuth metadata for %s", ErrMCPOAuth, serverURL)
}

func (m *OAuthManager) fetchJSON(ctx context.Context, client *http.Client, targetURL string, out any) error {
	if _, err := m.validateURL(targetURL); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxDiscoveryBytes)).Decode(out)
}

func (m *OAuthManager) registerClient(ctx context.Context, registrationEndpoint, redirectURI string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"client_name":                "go-chamber",
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, registrationEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: dynamic client registration returned %d", ErrMCPOAuth, resp.StatusCode)
	}
	var reg struct {
		ClientID string `json:"client_id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxDiscoveryBytes)).Decode(&reg); err != nil || reg.ClientID == "" {
		return "", fmt.Errorf("%w: dynamic client registration missing client_id", ErrMCPOAuth)
	}
	return reg.ClientID, nil
}

// StartAuth discovers OAuth endpoints, performs DCR if clientID is empty,
// generates PKCE S256 verifier/challenge, and returns the browser authorize URL.
func (m *OAuthManager) StartAuth(ctx context.Context, serverName, serverURL, redirectURI, clientID, scope string) (string, error) {
	meta, err := m.discover(ctx, serverURL)
	if err != nil {
		return "", err
	}
	cid := strings.TrimSpace(clientID)
	if cid == "" {
		if meta.RegistrationEndpoint == "" {
			return "", fmt.Errorf("%w: authorization server does not support dynamic client registration; supply client_id", ErrMCPOAuth)
		}
		cid, err = m.registerClient(ctx, meta.RegistrationEndpoint, redirectURI)
		if err != nil {
			return "", err
		}
	}
	verifier := randomBase64URL(32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := randomBase64URL(24)

	authURL, err := url.Parse(meta.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	q := authURL.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cid)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	if strings.TrimSpace(scope) != "" {
		q.Set("scope", strings.TrimSpace(scope))
	}
	authURL.RawQuery = q.Encode()

	now := time.Now().UTC()
	m.mu.Lock()
	for k, v := range m.pending {
		if now.After(v.expiresAt) {
			delete(m.pending, k)
		}
	}
	m.pending[state] = pendingOAuthFlow{
		serverKey:     ServerKey(serverURL),
		serverName:    serverName,
		serverURL:     serverURL,
		clientID:      cid,
		tokenEndpoint: meta.TokenEndpoint,
		redirectURI:   redirectURI,
		codeVerifier:  verifier,
		expiresAt:     now.Add(oauthStateTTL),
	}
	m.mu.Unlock()
	return authURL.String(), nil
}

// HandleCallback validates the one-time state, exchanges code+verifier for tokens,
// and stores the token set in the configured MCPOAuthTokenRepo.
func (m *OAuthManager) HandleCallback(ctx context.Context, serverName, state, code string) error {
	if strings.TrimSpace(state) == "" || strings.TrimSpace(code) == "" {
		return fmt.Errorf("%w: missing code or state", ErrMCPOAuthState)
	}
	m.mu.Lock()
	flow, ok := m.pending[state]
	if ok {
		delete(m.pending, state)
	}
	m.mu.Unlock()
	if !ok || time.Now().UTC().After(flow.expiresAt) || (serverName != "" && flow.serverName != serverName) {
		return ErrMCPOAuthState
	}

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {flow.redirectURI},
		"client_id":     {flow.clientID},
		"code_verifier": {flow.codeVerifier},
	}
	tok, err := m.exchangeToken(ctx, flow.tokenEndpoint, form)
	if err != nil {
		return err
	}
	tok.ServerKey = flow.serverKey
	tok.ServerURL = flow.serverURL
	tok.ClientID = flow.clientID
	tok.TokenEndpoint = flow.tokenEndpoint
	tok.UpdatedAt = time.Now().UTC()
	if m.repo == nil {
		return fmt.Errorf("%w: token store unavailable", ErrMCPOAuth)
	}
	return m.repo.SaveMCPOAuthToken(ctx, tok)
}

func (m *OAuthManager) exchangeToken(ctx context.Context, tokenEndpoint string, form url.Values) (extensions.MCPOAuthToken, error) {
	if _, err := m.validateURL(tokenEndpoint); err != nil {
		return extensions.MCPOAuthToken{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return extensions.MCPOAuthToken{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return extensions.MCPOAuthToken{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return extensions.MCPOAuthToken{}, fmt.Errorf("%w: token endpoint returned %d", ErrMCPOAuth, resp.StatusCode)
	}
	var payload struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		Scope        string `json:"scope"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxDiscoveryBytes)).Decode(&payload); err != nil || payload.AccessToken == "" {
		return extensions.MCPOAuthToken{}, fmt.Errorf("%w: invalid token response", ErrMCPOAuth)
	}
	var expiresAt time.Time
	if payload.ExpiresIn > 0 {
		expiresAt = time.Now().UTC().Add(time.Duration(payload.ExpiresIn) * time.Second)
	}
	tokenType := payload.TokenType
	if tokenType == "" {
		tokenType = "Bearer"
	}
	return extensions.MCPOAuthToken{
		AccessToken:  payload.AccessToken,
		RefreshToken: payload.RefreshToken,
		TokenType:    tokenType,
		Scope:        payload.Scope,
		ExpiresAt:    expiresAt,
	}, nil
}

// EnsureAccessToken returns a valid Bearer access token for serverURL if stored,
// refreshing it automatically when expired or forceRefresh is true.
func (m *OAuthManager) EnsureAccessToken(ctx context.Context, serverURL string, forceRefresh bool) (string, error) {
	if m == nil || m.repo == nil {
		return "", nil
	}
	key := ServerKey(serverURL)
	tok, err := m.repo.GetMCPOAuthToken(ctx, key)
	if err != nil || tok == nil {
		return "", err
	}
	needsRefresh := forceRefresh || (!tok.ExpiresAt.IsZero() && time.Now().UTC().Add(60*time.Second).After(tok.ExpiresAt))
	if !needsRefresh {
		return tok.AccessToken, nil
	}
	if tok.RefreshToken == "" || tok.TokenEndpoint == "" {
		if forceRefresh {
			return "", fmt.Errorf("%w: token expired and no refresh_token available", ErrMCPOAuth)
		}
		return tok.AccessToken, nil
	}
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	// Re-read after acquiring lock in case another goroutine already refreshed.
	tok, err = m.repo.GetMCPOAuthToken(ctx, key)
	if err != nil || tok == nil {
		return "", err
	}
	if !forceRefresh && !tok.ExpiresAt.IsZero() && time.Now().UTC().Add(60*time.Second).Before(tok.ExpiresAt) {
		return tok.AccessToken, nil
	}
	refreshed, err := m.exchangeToken(ctx, tok.TokenEndpoint, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tok.RefreshToken},
		"client_id":     {tok.ClientID},
	})
	if err != nil {
		return "", err
	}
	if refreshed.RefreshToken == "" {
		refreshed.RefreshToken = tok.RefreshToken
	}
	refreshed.ServerKey = tok.ServerKey
	refreshed.ServerURL = tok.ServerURL
	refreshed.ClientID = tok.ClientID
	refreshed.TokenEndpoint = tok.TokenEndpoint
	refreshed.UpdatedAt = time.Now().UTC()
	if err := m.repo.SaveMCPOAuthToken(ctx, refreshed); err != nil {
		return "", err
	}
	return refreshed.AccessToken, nil
}

func (m *OAuthManager) Disconnect(ctx context.Context, serverURL string) error {
	if m == nil || m.repo == nil {
		return nil
	}
	return m.repo.DeleteMCPOAuthToken(ctx, ServerKey(serverURL))
}

func (m *OAuthManager) ConnectedKeys(ctx context.Context) (map[string]bool, error) {
	if m == nil || m.repo == nil {
		return map[string]bool{}, nil
	}
	return m.repo.ListMCPOAuthKeys(ctx)
}

func randomBase64URL(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

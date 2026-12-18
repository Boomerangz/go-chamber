package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/nativetools"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type stubMCPOAuth struct {
	startedURL string
	connected  map[string]bool
	cbState    string
	cbCode     string
}

func (s *stubMCPOAuth) StartAuth(_ context.Context, _, _, _, _, _ string) (string, error) {
	return s.startedURL, nil
}
func (s *stubMCPOAuth) HandleCallback(_ context.Context, _, state, code string) error {
	s.cbState = state
	s.cbCode = code
	return nil
}
func (s *stubMCPOAuth) Disconnect(_ context.Context, serverURL string) error {
	delete(s.connected, strings.TrimRight(serverURL, "/"))
	return nil
}
func (s *stubMCPOAuth) ConnectedKeys(_ context.Context) (map[string]bool, error) {
	return s.connected, nil
}

func TestNativeSkillsCRUDAndMCPOAuthHTTP(t *testing.T) {
	ctx := t.Context()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "http.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	cwd := t.TempDir()
	userRoot := filepath.Join(t.TempDir(), ".agents", "skills")
	skillSvc := &nativetools.SkillService{ExtraRoots: []string{userRoot}, UserRoot: userRoot, Prefs: store.NativeSkillPrefs()}

	mcpSettings := nativecore.NewNativeMCPSettings(store.NativeMCP(), store.Sessions(), func(_ context.Context, d string) (string, error) { return d, nil }, nil)
	if err := mcpSettings.Save(ctx, "", "personal", nativecore.NativeMCPEntry{
		MCPConnection: domain.MCPConnection{Name: "remote-a", URL: "https://mcp.example.test/mcp"},
		Enabled:       true,
	}); err != nil {
		t.Fatal(err)
	}

	oauthStub := &stubMCPOAuth{
		startedURL: "https://auth.example.test/authorize?state=st1",
		connected:  map[string]bool{"https://mcp.example.test/mcp": true},
	}

	srv := httptest.NewServer(httpapi.NewServer(httpapi.Config{
		Token:          "tok",
		NativeSkills:   skillSvc,
		NativeMCP:      mcpSettings,
		NativeMCPOAuth: oauthStub,
	}))
	defer srv.Close()

	do := func(method, path, body string, auth bool) *http.Response {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if auth {
			req.Header.Set("Authorization", "Bearer tok")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	// 1. Skills PUT -> GET -> PATCH enabled -> DELETE
	r := do(http.MethodPut, "/api/native/skills/project/demo-skill?cwd="+cwd, `{"description":"Demo","body":"Step 1\n"}`, true)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("PUT skill status = %d", r.StatusCode)
	}
	_ = r.Body.Close()

	r = do(http.MethodGet, "/api/native/skills/demo-skill?cwd="+cwd, "", true)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("GET skill detail status = %d", r.StatusCode)
	}
	var detail extensions.SkillDetail
	_ = json.NewDecoder(r.Body).Decode(&detail)
	_ = r.Body.Close()
	if detail.Skill.Name != "demo-skill" || !strings.Contains(detail.Content, "Demo") {
		t.Fatalf("detail = %+v", detail)
	}

	r = do(http.MethodPatch, "/api/native/skills/demo-skill/enabled?cwd="+cwd, `{"enabled":false}`, true)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("PATCH enabled status = %d", r.StatusCode)
	}
	_ = r.Body.Close()

	r = do(http.MethodDelete, "/api/native/skills/project/demo-skill?cwd="+cwd, "", true)
	if r.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE skill status = %d", r.StatusCode)
	}
	_ = r.Body.Close()

	// 2. MCP OAuth status, start, public state-validated callback, disconnect
	r = do(http.MethodGet, "/api/native/mcp", "", true)
	var mcpOut struct {
		OAuthConnected map[string]bool `json:"oauthConnected"`
	}
	_ = json.NewDecoder(r.Body).Decode(&mcpOut)
	_ = r.Body.Close()
	if !mcpOut.OAuthConnected["personal:remote-a"] {
		t.Fatalf("expected oauthConnected for personal:remote-a, got %+v", mcpOut.OAuthConnected)
	}

	r = do(http.MethodPost, "/api/native/mcp/remote-a/oauth/start", `{"scope":"personal"}`, true)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("POST oauth/start status = %d", r.StatusCode)
	}
	_ = r.Body.Close()

	// Callback without Bearer token (simulating cross-site redirect from IdP) succeeds via state
	r = do(http.MethodGet, "/api/native/mcp/remote-a/oauth/callback?state=st1&code=cd1", "", false)
	if r.StatusCode != http.StatusOK || oauthStub.cbState != "st1" || oauthStub.cbCode != "cd1" {
		t.Fatalf("GET oauth/callback status=%d state=%q code=%q", r.StatusCode, oauthStub.cbState, oauthStub.cbCode)
	}
	_ = r.Body.Close()

	r = do(http.MethodDelete, "/api/native/mcp/remote-a/oauth?scope=personal", "", true)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("DELETE oauth status = %d", r.StatusCode)
	}
	_ = r.Body.Close()
}

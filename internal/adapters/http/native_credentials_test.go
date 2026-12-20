package httpapi_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/openai"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

func TestHTTPNativeCredentialsWriteOnly(t *testing.T) {
	dir := t.TempDir()
	orStore := &openai.OpenRouterKeyStore{
		ManagedPath: filepath.Join(dir, "openrouter.key"),
		EnvKey:      "sk-or-secret-env",
	}
	codexAuth := &openai.CodexAuth{Path: filepath.Join(dir, "codex.json")}
	creds := nativecore.NewNativeCredentials(orStore, codexAuth, nil)
	srv := httpapi.NewServer(httpapi.Config{Token: "tok", NativeCredentials: creds})

	// GET status never leaks secret
	req := httptest.NewRequest(http.MethodGet, "/api/settings/native/credentials", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "sk-or-secret-env") {
		t.Fatalf("GET credentials: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Import legacy env key
	req = httptest.NewRequest(http.MethodPost, "/api/settings/native/credentials/openrouter/import", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source":"managed"`) || strings.Contains(rec.Body.String(), "sk-or-secret-env") {
		t.Fatalf("POST import: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// PUT new key
	req = httptest.NewRequest(http.MethodPut, "/api/settings/native/credentials/openrouter", bytes.NewReader([]byte(`{"key":"sk-or-brand-new"}`)))
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "sk-or-brand-new") {
		t.Fatalf("PUT key: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// DELETE managed key falls back to env
	req = httptest.NewRequest(http.MethodDelete, "/api/settings/native/credentials/openrouter", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"source":"env"`) {
		t.Fatalf("DELETE key: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHTTPNativeCodexGatewaySettings(t *testing.T) {
	dir := t.TempDir()
	store := &openai.CodexGatewayStore{Path: filepath.Join(dir, "codex-gateway.json"), ImportPath: filepath.Join(dir, "config.toml")}
	changes := 0
	creds := nativecore.NewNativeCredentials(nil, nil, func() { changes++ }).WithCodexGateway(store)
	srv := httpapi.NewServer(httpapi.Config{Token: "tok", NativeCredentials: creds})
	base := "/api/settings/native/credentials"
	request := func(method, path, body, authorization string, status int, want string) {
		t.Helper()
		req := httptest.NewRequest(method, base+path, strings.NewReader(body))
		req.Header.Set("Authorization", authorization)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != status || !strings.Contains(rec.Body.String(), want) || strings.Contains(rec.Body.String(), "gateway-secret") {
			t.Fatalf("%s %s: status %d body %s", method, path, rec.Code, rec.Body.String())
		}
		if status == http.StatusOK && rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("credential status response can be cached")
		}
	}
	const gateway = "/codex/gateway"
	const valid = `{"baseUrl":"https://gateway.example/v1","token":"gateway-secret"}`
	request(http.MethodPut, gateway, valid, "", http.StatusUnauthorized, "")
	request(http.MethodGet, "", "", "Bearer tok", http.StatusOK, `"codexGateway":{}`)
	request(http.MethodPut, gateway, `{"baseUrl":"http://gateway.example/v1","token":"gateway-secret"}`, "Bearer tok", http.StatusBadRequest, "HTTPS")
	request(http.MethodPut, gateway, valid, "Bearer tok", http.StatusOK, `"baseUrl":"https://gateway.example/v1"`)
	request(http.MethodGet, "", "", "Bearer tok", http.StatusOK, `"baseUrl":"https://gateway.example/v1"`)
	request(http.MethodDelete, gateway, "", "Bearer tok", http.StatusOK, `"codexGateway":{}`)
	request(http.MethodPost, gateway+"/import", valid, "Bearer tok", http.StatusConflict, "Codex config")
	if err := os.WriteFile(store.ImportPath, []byte(`model_provider = "proxy"
[model_providers.proxy]
base_url = "https://imported.example/v1"
wire_api = "responses"
requires_openai_auth = true
http_headers = { "X-Proxy-Token" = "gateway-secret" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	request(http.MethodGet, "", "", "Bearer tok", http.StatusOK, `"importBaseUrl":"https://imported.example/v1"`)
	request(http.MethodPost, gateway+"/import", `{"baseUrl":"https://imported.example/v1"}`, "Bearer tok", http.StatusOK, `"baseUrl":"https://imported.example/v1"`)
	if changes != 3 {
		t.Fatalf("model cache invalidations = %d", changes)
	}
}

package httpapi_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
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

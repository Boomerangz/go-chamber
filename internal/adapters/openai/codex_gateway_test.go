package openai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestCodexGatewayRoutesCatalogAndInference(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer native-access" || r.Header.Get("ChatGPT-Account-ID") != "native-account" {
			t.Error("missing Native OAuth credentials")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /direct/codex/v1/models":
			if r.Header.Get("X-Proxy-Token") != "gateway-secret" || r.URL.Query().Get("client_version") != defaultCatalogClientVersion {
				t.Error("missing gateway catalog credentials or client version")
			}
			_, _ = fmt.Fprint(w, `{"data":[{"id":"gateway-model"}]}`)
		case "POST /direct/codex/v1/responses":
			if r.Header.Get("X-Proxy-Token") != "gateway-secret" {
				t.Error("missing gateway inference credentials")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[]}}\n\n")
		case "GET /codex/models":
			if r.Header.Get("X-Proxy-Token") != "" {
				t.Error("gateway token leaked on the direct route")
			}
			_, _ = fmt.Fprint(w, `{"models":[{"slug":"direct-model","visibility":"list"}]}`)
		default:
			t.Errorf("unexpected method and path: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "native", "codex-gateway.json")
	store := &CodexGatewayStore{Path: path}
	client := &Client{Wire: Codex, BaseURL: srv.URL, Gateway: &CodexGatewayStore{Path: path}, HTTP: srv.Client(),
		Credentials: StaticCredentials{Token: "native-access", AccountID: "native-account"}}
	assertModel := func(want string) {
		t.Helper()
		models, err := client.ListModels(ctx)
		if err != nil || len(models) != 1 || models[0].ID != want {
			t.Fatalf("wanted model %q, got %v (%v)", want, models, err)
		}
	}
	assertModel("direct-model")
	base := srv.URL + "/direct/codex/v1"
	if err := store.Save(ctx, base+"/", "gateway-secret"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("gateway file mode %o", info.Mode().Perm())
	}
	if got, err := store.BaseURL(ctx); err != nil || got != base {
		t.Fatalf("gateway base URL %q, %v", got, err)
	}
	assertModel("gateway-model")
	if _, err := client.Stream(ctx, domain.ModelRequest{Model: "gateway-model"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`corrupt`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ListModels(ctx); err == nil {
		t.Fatal("invalid saved gateway silently fell back to the direct route")
	}
	if err := store.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	assertModel("direct-model")
}

func TestCodexGatewayRejectsInvalidSettings(t *testing.T) {
	ctx := context.Background()
	base := "https://gateway.example/v1"
	store := &CodexGatewayStore{Path: filepath.Join(t.TempDir(), "gateway.json")}
	if err := store.Save(ctx, base, "original"); err != nil {
		t.Fatal(err)
	}
	for _, badURL := range []string{"", "http://gateway.example", "https://:443", "https://user@gateway.example", base + "?", base + "?key=secret", base + "#fragment"} {
		if err := store.Save(ctx, badURL, "new-token"); !errors.Is(err, nativecore.ErrInvalidCodexGatewayURL) {
			t.Errorf("invalid base URL accepted: %q (%v)", badURL, err)
		}
	}
	for _, badToken := range []string{"", "white space", "fake\r\nX-Other: value"} {
		if err := store.Save(ctx, base, badToken); !errors.Is(err, nativecore.ErrInvalidCodexGatewayToken) {
			t.Errorf("invalid token accepted: %v", err)
		}
	}
	if got, err := store.BaseURL(ctx); err != nil || got != base {
		t.Fatalf("original gateway was replaced: %q %v", got, err)
	}
}

func TestCodexGatewayImportsOnlyTheActiveCompatibleProfile(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store := &CodexGatewayStore{Path: filepath.Join(dir, "native", "gateway.json"), ImportPath: filepath.Join(dir, "config.toml")}
	if got := store.ImportBaseURL(ctx); got != "" {
		t.Fatalf("unexpected import URL %q without a config file", got)
	}
	write := func(provider, base string) {
		t.Helper()
		content := fmt.Sprintf(`model_provider = %q
[model_providers.unselected]
base_url = "https://another.example/v1"
wire_api = "responses"
requires_openai_auth = true
http_headers = { "X-Proxy-Token" = "different-secret" }
[model_providers.proxy]
base_url = %q
wire_api = "responses"
requires_openai_auth = true
[model_providers.proxy.http_headers]
"x-proxy-token" = "imported-secret"
"Authorization" = "do-not-import"
`, provider, base)
		if err := os.WriteFile(store.ImportPath, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const base = "https://gateway.example/v1"
	write("openai", base)
	if got := store.ImportBaseURL(ctx); got != "" {
		t.Fatalf("unselected provider offered for import: %q", got)
	}
	write("proxy", base)
	if got := store.ImportBaseURL(ctx); got != base {
		t.Fatalf("import URL = %q", got)
	}
	write("proxy", base+"/new")
	if err := store.Import(ctx, base); !errors.Is(err, nativecore.ErrCodexGatewayImportUnavailable) {
		t.Fatalf("changed provider imported without user preview: %v", err)
	}
	if err := store.Import(ctx, base+"/new"); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != `{"baseUrl":"https://gateway.example/v1/new","token":"imported-secret"}` {
		t.Fatal("import did not save only the gateway URL and token")
	}
}

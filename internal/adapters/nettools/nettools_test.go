package nettools

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func handlerClient(h http.Handler) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			res := rec.Result()
			res.Request = req
			return res, nil
		}),
	}
}

func TestWebSearchProviders(t *testing.T) {
	t.Run("brave", func(t *testing.T) {
		client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Subscription-Token") != "brave-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("q") != "golang" || r.URL.Query().Get("count") != "3" {
				t.Fatalf("unexpected query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"web":{"results":[{"title":"Go","url":"https://go.dev","description":"Go language"}]}}`))
		}))

		reg := extensions.NewToolRegistry()
		if err := reg.RegisterProvider(Provider{
			Load: func(context.Context) (nativecore.NativeWebSettingsValue, error) {
				return nativecore.NativeWebSettingsValue{Enabled: true, Provider: "brave", Endpoint: "https://brave.test/search", CredentialEnv: "BRAVE_KEY", MaxResults: 3}, nil
			},
			Getenv: func(k string) string {
				if k == "BRAVE_KEY" {
					return "brave-secret"
				}
				return ""
			},
			SearchClient: client,
		}); err != nil {
			t.Fatal(err)
		}
		tools, err := reg.Build(context.Background(), extensions.ToolBuild{}, extensions.ToolSelection{})
		if err != nil {
			t.Fatal(err)
		}
		if tools.NeedsApproval(domain.ModelToolCall{Name: "web_search"}) {
			t.Fatal("web_search must not require approval")
		}
		out, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "web_search", Arguments: []byte(`{"query":"golang"}`)})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, "untrusted data") || !strings.Contains(out, "<web_search_results>") || !strings.Contains(out, "https://go.dev") {
			t.Fatalf("unexpected output: %s", out)
		}
	})

	t.Run("tavily", func(t *testing.T) {
		client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer tav-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"query":"test"`) {
				t.Fatalf("unexpected body: %s", body)
			}
			_, _ = w.Write([]byte(`{"results":[{"title":"T","url":"https://example.com","content":"Snippet"}]}`))
		}))

		reg := extensions.NewToolRegistry()
		_ = reg.RegisterProvider(Provider{
			Load: func(context.Context) (nativecore.NativeWebSettingsValue, error) {
				return nativecore.NativeWebSettingsValue{Enabled: true, Provider: "tavily", Endpoint: "https://tavily.test/search", CredentialEnv: "TAV_KEY", MaxResults: 5}, nil
			},
			Getenv:       func(string) string { return "tav-secret" },
			SearchClient: client,
		})
		tools, _ := reg.Build(context.Background(), extensions.ToolBuild{}, extensions.ToolSelection{})
		out, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "web_search", Arguments: []byte(`{"query":"test"}`)})
		if err != nil || !strings.Contains(out, "Snippet") {
			t.Fatalf("tavily failed: %q %v", out, err)
		}
	})

	t.Run("searxng_empty_and_errors", func(t *testing.T) {
		var status atomic.Int32
		status.Store(200)
		client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if code := int(status.Load()); code != 200 {
				w.WriteHeader(code)
				return
			}
			_, _ = w.Write([]byte(`{"results":[]}`))
		}))

		reg := extensions.NewToolRegistry()
		_ = reg.RegisterProvider(Provider{
			Load: func(context.Context) (nativecore.NativeWebSettingsValue, error) {
				return nativecore.NativeWebSettingsValue{Enabled: true, Provider: "searxng", Endpoint: "http://localhost:8080"}, nil
			},
			SearchClient: client,
		})
		tools, _ := reg.Build(context.Background(), extensions.ToolBuild{}, extensions.ToolSelection{})
		out, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "web_search", Arguments: []byte(`{"query":"nothing"}`)})
		if err != nil || out != "No results" {
			t.Fatalf("expected No results, got %q %v", out, err)
		}
		status.Store(429)
		if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "web_search", Arguments: []byte(`{"query":"rate"}`)}); err == nil || !strings.Contains(err.Error(), "429") {
			t.Fatalf("expected 429 error, got %v", err)
		}
	})

	t.Run("missing_credential", func(t *testing.T) {
		reg := extensions.NewToolRegistry()
		_ = reg.RegisterProvider(Provider{
			Load: func(context.Context) (nativecore.NativeWebSettingsValue, error) {
				return nativecore.NativeWebSettingsValue{Enabled: true, Provider: "brave", CredentialEnv: "MISSING_ENV"}, nil
			},
			Getenv: func(string) string { return "" },
		})
		tools, _ := reg.Build(context.Background(), extensions.ToolBuild{}, extensions.ToolSelection{})
		if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "web_search", Arguments: []byte(`{"query":"x"}`)}); err == nil || !strings.Contains(err.Error(), "credential is not configured") {
			t.Fatalf("expected credential error, got %v", err)
		}
	})
}

func TestWebFetchSSRFAndHTML(t *testing.T) {
	client := handlerClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><head><title>Test Page</title><script>alert(1)</script><style>body{}</style></head><body><h1>Heading</h1><p>Hello <a href="https://example.com">link</a></p></body></html>`))
		case "/bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("binary"))
		case "/big":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(strings.Repeat("a", maxFetchResp+10)))
		}
	}))

	reg := extensions.NewToolRegistry()
	_ = reg.RegisterProvider(Provider{
		Load: func(context.Context) (nativecore.NativeWebSettingsValue, error) {
			return nativecore.NativeWebSettingsValue{FetchEnabled: true, FetchTimeoutSeconds: 10}, nil
		},
		FetchClient: client,
	})
	tools, _ := reg.Build(context.Background(), extensions.ToolBuild{}, extensions.ToolSelection{})

	for _, blocked := range []string{
		"http://localhost/x",
		"http://127.0.0.1/x",
		"http://10.0.0.1/x",
		"http://169.254.169.254/latest/meta-data",
		"http://[::1]/x",
		"http://[::ffff:127.0.0.1]/x",
		"https://user:pass@example.com/",
		"ftp://example.com/file",
	} {
		arg, _ := json.Marshal(map[string]string{"url": blocked})
		if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "web_fetch", Arguments: arg}); err == nil {
			t.Fatalf("expected SSRF/URL rejection for %q", blocked)
		}
	}

	// Test DNS rebinding protection in fetchClient DialContext.
	b := &webBinding{
		provider: Provider{
			LookupIP: func(context.Context, string) ([]net.IPAddr, error) {
				return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
			},
		},
		cfg: nativecore.NativeWebSettingsValue{FetchEnabled: true, FetchTimeoutSeconds: 5},
	}
	if _, err := b.executeFetch(context.Background(), domain.ModelToolCall{Name: "web_fetch", Arguments: []byte(`{"url":"https://rebind.example.com/"}`)}); err == nil || !strings.Contains(err.Error(), "blocked non-public IP") {
		t.Fatalf("expected DNS rebinding block, got %v", err)
	}

	out, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "web_fetch", Arguments: []byte(`{"url":"https://example.com/html"}`)})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Untrusted external web content", "Test Page", "## Heading", "[link](https://example.com)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q missing %q", out, want)
		}
	}
	if strings.Contains(out, "alert(1)") {
		t.Fatalf("script content leaked into output: %q", out)
	}
	if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "web_fetch", Arguments: []byte(`{"url":"https://example.com/bin"}`)}); err == nil || !strings.Contains(err.Error(), "unsupported content type") {
		t.Fatalf("expected unsupported content type, got %v", err)
	}
	if _, err := tools.Execute(context.Background(), domain.ModelToolCall{Name: "web_fetch", Arguments: []byte(`{"url":"https://example.com/big"}`)}); err == nil || !strings.Contains(err.Error(), "2 MiB") {
		t.Fatalf("expected 2 MiB limit error, got %v", err)
	}
}

func TestWebPrepareTogglesTools(t *testing.T) {
	var cfg atomic.Value
	cfg.Store(nativecore.NativeWebSettingsValue{})

	reg := extensions.NewToolRegistry()
	_ = reg.RegisterProvider(Provider{
		Load: func(context.Context) (nativecore.NativeWebSettingsValue, error) {
			return cfg.Load().(nativecore.NativeWebSettingsValue), nil
		},
	})
	tools, err := reg.Build(context.Background(), extensions.ToolBuild{}, extensions.ToolSelection{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Definitions()) != 0 {
		t.Fatalf("expected 0 tools when disabled, got %+v", tools.Definitions())
	}

	cfg.Store(nativecore.NativeWebSettingsValue{Enabled: true, FetchEnabled: true, Provider: "searxng", Endpoint: "http://localhost:8080"})
	changed, err := tools.(interface {
		Prepare(context.Context) ([]string, error)
	}).Prepare(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 2 || len(tools.Definitions()) != 2 {
		t.Fatalf("expected 2 changed & 2 defs, got changed=%v defs=%+v", changed, tools.Definitions())
	}

	roTools, err := reg.Build(context.Background(), extensions.ToolBuild{}, extensions.ToolSelection{ToolSets: []string{"read-only"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(roTools.Definitions()) != 2 {
		t.Fatalf("expected read-only toolSet to include web_search and web_fetch, got %+v", roTools.Definitions())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

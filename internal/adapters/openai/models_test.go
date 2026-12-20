package openai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestOpenRouterCatalogReasoningOptions(t *testing.T) {
	models, err := decodeModels([]byte(`{"data":[
		{"id":"example/strict","reasoning":{"supported_efforts":["high","none","low"],"default_effort":"high","mandatory":true}},
		{"id":"example/all","reasoning":{"supported_efforts":null,"default_effort":"none"}},
		{"id":"example/budget","reasoning":{"supports_max_tokens":true}},
		{"id":"example/plain"}
	]}`), OpenRouter, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(models[0].Efforts, []string{"high", "low"}) || models[0].DefaultEffort != "high" {
		t.Fatalf("strict model %+v", models[0])
	}
	if !slices.Contains(models[1].Efforts, "medium") || !slices.Contains(models[1].Efforts, "none") || models[1].DefaultEffort != "" {
		t.Fatalf("model with unrestricted efforts %+v", models[1])
	}
	if len(models[2].Efforts)+len(models[3].Efforts) != 0 {
		t.Fatalf("effort was advertised without capability: %+v", models[2:])
	}
}

func TestLiveModelCatalogProtocols(t *testing.T) {
	for _, wire := range []Wire{Codex, OpenRouter, Responses} {
		t.Run(string(wire), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer key" {
					t.Error("wrong catalog request")
				}
				if wire == Codex {
					if r.URL.Path != "/codex/models" || r.URL.Query().Get("client_version") != defaultCatalogClientVersion || r.Header.Get("ChatGPT-Account-ID") != "account" {
						t.Error("wrong Codex catalog route")
					}
					_, _ = fmt.Fprint(w, `{"models":[{"slug":"fresh-codex","display_name":"Fresh Codex","visibility":"list","supported_in_api":true,"input_modalities":["text","image"],"default_reasoning_level":"medium","supported_reasoning_levels":[{"effort":"low"},{"effort":"medium"}]},{"slug":"internal","visibility":"hide","supported_in_api":true}]}`)
				} else {
					if r.URL.Path != "/models" || r.Header.Get("ChatGPT-Account-ID") != "" {
						t.Error("wrong compatible catalog route")
					}
					_, _ = fmt.Fprint(w, `{"data":[{"id":"vendor/new-model","name":"New model","architecture":{"input_modalities":["text","image"]},"supported_parameters":["reasoning"]}]}`)
				}
			}))
			defer srv.Close()
			models, err := (&Client{Wire: wire, BaseURL: srv.URL, Credentials: StaticCredentials{Token: "key", AccountID: "account"}}).ListModels(context.Background())
			if err != nil || len(models) != 1 {
				t.Fatalf("%+v %v", models, err)
			}
			if models[0].Images == nil || !*models[0].Images {
				t.Fatal("lost image capability")
			}
			if wire == Codex && (models[0].ID != "fresh-codex" || len(models[0].Efforts) != 2 || models[0].DefaultEffort != "medium") {
				t.Fatalf("%+v", models[0])
			}
			if wire != Codex && models[0].ID != "vendor/new-model" {
				t.Fatalf("%+v", models[0])
			}
		})
	}
}

func TestCodexCatalogFollowsAvailableClientVersions(t *testing.T) {
	var installed, published string
	tests := []struct{ installed, published, override, want string }{
		{"0.1.0", "", "", defaultCatalogClientVersion},
		{"0.999.1", "", "", "0.999.1"},
		{"0.999.2", "0.999.1", "", "0.999.2"},
		{"", "0.999.3", "", "0.999.3"},
		{"", "0.999.4", "", "0.999.4"},
		{"", "", "", defaultCatalogClientVersion},
		{"0.999.2", "0.999.4", "0.300.0", "0.300.0"},
	}
	versions := make(chan string, len(tests))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		versions <- r.URL.Query().Get("client_version")
		_, _ = fmt.Fprint(w, `{"models":[{"slug":"model","visibility":"list"}]}`)
	}))
	defer srv.Close()
	client := &Client{
		Wire: Codex, BaseURL: srv.URL, Credentials: StaticCredentials{Token: "key", AccountID: "account"},
		CodexCLIVersion: func(context.Context) string { return installed },
		CodexReleaseVersion: func(context.Context) string {
			return published
		},
	}
	for _, tc := range tests {
		installed, published, client.CatalogClientVersion = tc.installed, tc.published, tc.override
		if _, err := client.ListModels(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := <-versions; got != tc.want {
			t.Fatalf("client version with installed %q, published %q and override %q: got %q, want %q", tc.installed, tc.published, tc.override, got, tc.want)
		}
	}
}

func TestModelCatalogRejectsBadResponses(t *testing.T) {
	for _, body := range []string{`{`, `{}`, `{"data":[{}]}`, `{"data":[{"id":"x"},{"id":"x"}]}`} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, body) }))
			defer srv.Close()
			if _, err := (&Client{Wire: OpenRouter, BaseURL: srv.URL, Credentials: StaticCredentials{Token: "key"}}).ListModels(context.Background()); err == nil {
				t.Fatal("invalid catalog accepted")
			}
		})
	}
}

func TestCatalogDoesNotFollowRedirectsOrExposeErrorBodies(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusTemporaryRedirect} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			requests := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests++
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(status)
				_, _ = fmt.Fprint(w, "private-body")
			}))
			defer srv.Close()
			_, err := (&Client{Wire: OpenRouter, BaseURL: srv.URL, Credentials: StaticCredentials{Token: "key"}}).ListModels(context.Background())
			if err == nil || err.Error() != fmt.Sprintf("model endpoint returned HTTP %d", status) || requests != 1 {
				t.Fatalf("requests=%d error=%v", requests, err)
			}
		})
	}
}

func TestCatalogContextWindows(t *testing.T) {
	for _, tc := range []struct {
		wire Wire
		body string
	}{{Codex, `{"models":[{"slug":"m","visibility":"list","context_window":200000}]}`}, {OpenRouter, `{"data":[{"id":"m","context_length":200000}]}`}} {
		models, err := decodeModels([]byte(tc.body), tc.wire, false)
		if err != nil || models[0].ContextWindow != 200000 {
			t.Fatalf("%v %v", models, err)
		}
	}
}

func TestRouterCatalogReportsStructuredOutputSupport(t *testing.T) {
	models, err := decodeModels([]byte(`{"data":[
		{"id":"with/schema","supported_parameters":["response_format","structured_outputs"]},
		{"id":"json/only","supported_parameters":["response_format"]},
		{"id":"unknown/capability"}
	]}`), OpenRouter, false)
	if err != nil || len(models) != 3 || !models[0].StructuredOutput || models[1].StructuredOutput || models[2].StructuredOutput {
		t.Fatalf("structured output capability: %+v, %v", models, err)
	}
}

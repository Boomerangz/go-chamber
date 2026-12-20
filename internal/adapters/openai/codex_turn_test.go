package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestCodexTurnStateIsolation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		state := r.Header.Get("ChatGPT-Account-ID") + "-new"
		if r.Header.Get("X-Codex-Turn-State") != "" {
			state = "replacement"
		}
		w.Header().Set("X-Codex-Turn-State", state)
		frame(w, map[string]any{"type": "response.completed", "response": map[string]any{
			"status": "completed", "output": []any{map[string]any{
				"type": "message", "content": []any{map[string]any{
					"type": "output_text", "text": r.Header.Get("Session-Id") + "/" + r.Header.Get("X-Codex-Turn-State"),
				}},
			}},
		}})
	}))
	defer srv.Close()
	client := &Client{Wire: Codex, BaseURL: srv.URL}
	first := client.WithModelTurn(t.Context())
	second := client.WithModelTurn(t.Context())
	check := func(ctx context.Context, session domain.SessionID, account, want string) {
		t.Helper()
		client.Credentials = StaticCredentials{AccountID: account, Token: "test"}
		result, err := client.Stream(ctx, domain.ModelRequest{Model: "test", SessionID: session}, nil)
		if err != nil || result.Message.Text != want {
			t.Fatalf("got %q, %v, want %q", result.Message.Text, err, want)
		}
	}
	check(first, "a", "one", "a/")
	check(second, "b", "two", "b/")
	check(first, "a", "one", "a/one-new")
	check(second, "b", "two", "b/two-new")
	check(first, "a", "one", "a/one-new") // Keep the first token even if later responses differ.
	check(first, "b", "one", "b/")
	check(first, "a", "two", "a/")
	check(t.Context(), "a", "one", "a/")
	check(first, "", "one", "/")
	client.Wire = Responses
	check(first, "a", "one", "/")
}

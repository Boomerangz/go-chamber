package native

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/adapters/openai"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type codexTransport func(*http.Request) (*http.Response, error)

func (f codexTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCodexCacheRoutingAcrossNativeTurns(t *testing.T) {
	f, catalog := testFactory(t)
	calls := 0
	transport := codexTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		var body struct {
			Key string `json:"prompt_cache_key"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		calls++
		if id := r.Header.Get("session-id"); id != "session-a" || id != body.Key {
			t.Errorf("request %d: session-id=%q cache key=%q", calls, id, body.Key)
		}
		want := ""
		if calls%2 == 0 {
			want = fmt.Sprintf("state-%d", calls-1)
		}
		if got := r.Header.Get("x-codex-turn-state"); got != want {
			t.Errorf("request %d: turn state=%q, want %q", calls, got, want)
		}
		item := `{"type":"message","content":[{"type":"output_text","text":"done"}]}`
		if calls%2 == 1 {
			item = fmt.Sprintf(`{"type":"function_call","call_id":"call_%d","name":"update_plan","arguments":"{\"plan\":[{\"step\":\"test\",\"status\":\"completed\"}]}"}`, calls)
		}
		header := make(http.Header)
		header.Set("Content-Type", "text/event-stream")
		header.Set("x-codex-turn-state", fmt.Sprintf("state-%d", calls))
		event := `data: {"type":"response.completed","response":{"status":"completed","output":[` + item + `]}}` + "\n\n"
		return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(event))}, nil
	})
	f.Providers["codex"] = Provider{Catalog: catalog, Client: &openai.Client{
		Wire: openai.Codex, HTTP: &http.Client{Transport: transport},
		Credentials: openai.StaticCredentials{AccountID: "test", Token: "test"},
	}}
	ctx := context.Background()
	rt, err := f.Start(ctx, app.StartRequest{SessionID: "session-a", Agent: domain.AgentNative, Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range []domain.TurnID{"one", "two"} {
		if err := rt.Send(ctx, turn, "plan"); err != nil {
			t.Fatal(err)
		}
		endTurn(t, rt)
	}
	if calls != 4 {
		t.Fatalf("expected two requests per turn, got %d requests", calls)
	}
}

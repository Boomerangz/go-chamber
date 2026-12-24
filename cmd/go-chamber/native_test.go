package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeHTTPChatAndForkWithCompatibleProvider(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-key" {
			t.Error("missing provider key")
		}
		if r.URL.Path == "/models" {
			_, _ = fmt.Fprint(w, `{"data":[{"id":"test/model","name":"Test model"}]}`)
			return
		}
		if r.URL.Path != "/chat/completions" {
			t.Error("wrong provider route")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		answer := "native hello"
		if strings.Contains(string(body), "fork message") {
			answer = "fork response"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", answer)
	}))
	defer provider.Close()
	dir := t.TempDir()
	key := filepath.Join(dir, "router.key")
	if err := os.WriteFile(key, []byte("fake-key"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &syncBuf{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"-addr", "127.0.0.1:0", "-data", dir, "-tmux=false", "-native-openrouter-url", provider.URL, "-native-openrouter-key-file", key}, out)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})
	re := regexp.MustCompile(`http://(\S+)/\?token=(\w+)`)
	var match []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		match = re.FindStringSubmatch(out.String())
		if match != nil {
			break
		}
	}
	if match == nil {
		t.Fatalf("no startup URL: %s", out.String())
	}
	request := func(method, path, body string) []byte {
		t.Helper()
		req, _ := http.NewRequest(method, "http://"+match[1]+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+match[2])
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 400 {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, raw)
		}
		return raw
	}
	models := request("GET", "/api/agents/native/models", "")
	if !strings.Contains(string(models), "openrouter:test/model") {
		t.Fatalf("%s", models)
	}
	raw, _ := json.Marshal(map[string]string{"agent": "native", "cwd": dir, "model": "openrouter:test/model"})
	var session struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(request("POST", "/api/sessions", string(raw)), &session); err != nil {
		t.Fatal(err)
	}
	request("POST", "/api/sessions/"+session.ID+"/messages", `{"text":"hi"}`)
	completed := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		history := request("GET", "/api/sessions/"+session.ID+"/events", "")
		if strings.Contains(string(history), "native hello") && strings.Contains(string(history), "turn.ended") {
			completed = true
			break
		}
	}
	if !completed {
		t.Fatal("native response missing")
	}
	var fork struct {
		ID     string `json:"id"`
		ForkOf string `json:"forkOf"`
	}
	if err := json.Unmarshal(request("POST", "/api/sessions/"+session.ID+"/fork", ""), &fork); err != nil {
		t.Fatal(err)
	}
	if fork.ID == "" || fork.ID == session.ID || fork.ForkOf != session.ID {
		t.Fatalf("fork = %+v, parent = %s", fork, session.ID)
	}
	request("POST", "/api/sessions/"+fork.ID+"/messages", `{"text":"fork message"}`)
	var forkHistory []byte
	completed = false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		forkHistory = request("GET", "/api/sessions/"+fork.ID+"/events", "")
		responseAt := strings.Index(string(forkHistory), "fork response")
		if strings.Contains(string(forkHistory), "fork message") && responseAt >= 0 && strings.Contains(string(forkHistory)[responseAt:], "turn.ended") {
			completed = true
			break
		}
	}
	if !completed {
		t.Fatalf("fork response or history missing: %s", forkHistory)
	}
	parentHistory := request("GET", "/api/sessions/"+session.ID+"/events", "")
	if strings.Contains(string(parentHistory), "fork message") || strings.Contains(string(parentHistory), "fork response") {
		t.Fatalf("fork events leaked into parent history: %s", parentHistory)
	}
	store, err := sqlite.Open(filepath.Join(dir, "go-chamber.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	readHistory := func(id string) []domain.Event {
		t.Helper()
		events, err := store.Events().History(context.Background(), domain.SessionID(id), 0)
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
	var userTurn, assistantTurn domain.TurnID
	ended := false
	for _, event := range readHistory(fork.ID) {
		if event.Type == domain.EventItemUpdated && event.Item != nil && event.Item.Status == domain.ItemCompleted {
			switch {
			case event.Item.Kind == domain.ItemUserMessage && event.Item.Text == "fork message":
				userTurn = event.Item.TurnID
			case event.Item.Kind == domain.ItemAssistantMessage && event.Item.Text == "fork response":
				assistantTurn = event.Item.TurnID
			}
		}
		if event.Type == domain.EventTurnEnded && event.Result != nil && event.Result.Text == "fork response" {
			ended = true
		}
	}
	if userTurn == "" || userTurn != assistantTurn || !ended {
		t.Fatalf("fork SQLite history missing completed turn: user=%q assistant=%q ended=%v", userTurn, assistantTurn, ended)
	}
	for _, event := range readHistory(session.ID) {
		if event.Item != nil && (event.Item.Text == "fork message" || event.Item.Text == "fork response") ||
			event.Result != nil && event.Result.Text == "fork response" {
			t.Fatalf("fork event leaked into parent SQLite history: %+v", event)
		}
	}
}

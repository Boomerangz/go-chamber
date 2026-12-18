package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestTeamBoardEndpoint(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	root, _ := domain.NewSession("root-1", domain.AgentNative, "/w")
	child, _ := domain.NewChildSession("child-1", domain.AgentNative, "/w", "root-1")
	claude, _ := domain.NewSession("claude-1", domain.AgentClaude, "/w")
	for _, s := range []*domain.Session{root, child, claude} {
		if err := store.Sessions().Save(ctx, s.Snapshot()); err != nil {
			t.Fatal(err)
		}
	}

	boards := nativecore.NewTeamBoards(store.TeamBoards(), store.Sessions(), nil, nil)
	if _, err := boards.Create(ctx, "root-1", nativecore.TeamCreateInput{Subject: "Ship PLAN5"}); err != nil {
		t.Fatal(err)
	}

	srv := httpapi.NewServer(httpapi.Config{Token: "tok", TeamBoards: boards})

	// Unauthorized without token
	req := httptest.NewRequest(http.MethodGet, "/api/sessions/root-1/team", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token status = %d, want 401", rec.Code)
	}

	// Child sees root's board
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/child-1/team", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("child status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var got domain.TeamBoard
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.RootID != "root-1" || len(got.Tasks) != 1 || got.Tasks[0].Subject != "Ship PLAN5" {
		t.Fatalf("got board = %+v", got)
	}

	// Non-Native returns 400
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/claude-1/team", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("claude status = %d, want 400", rec.Code)
	}

	// Unknown returns 404
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/missing/team", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status = %d, want 404", rec.Code)
	}
}

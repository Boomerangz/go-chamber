package httpapi_test

import (
	"bytes"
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

func TestNativeLSPEndpoints(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "lsp-http.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	s, _ := domain.NewSession("s1", domain.AgentNative, "/proj")
	if err := store.Sessions().Save(ctx, s.Snapshot()); err != nil {
		t.Fatal(err)
	}
	settings := nativecore.NewNativeLSPSettings(store.NativeLSP(), store.Sessions(), func(_ context.Context, d string) (string, error) { return d, nil })
	srv := httpapi.NewServer(httpapi.Config{Token: "tok", NativeLSP: settings})

	// Unauthorized
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/native/lsp", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}

	// PUT valid personal server
	body := `{"enabled":true,"command":"gopls","args":["serve"],"extensions":{".go":"go"}}`
	req := httptest.NewRequest(http.MethodPut, "/api/native/lsp/personal/gopls?session=s1", bytes.NewBufferString(body))
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var list nativecore.NativeLSPList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Project != "/proj" || len(list.Servers) != 1 || list.Servers[0].Name != "gopls" {
		t.Fatalf("list = %+v", list)
	}

	// PUT invalid server -> 400
	req = httptest.NewRequest(http.MethodPut, "/api/native/lsp/personal/gopls", bytes.NewBufferString(`{"enabled":true,"command":"","extensions":{}}`))
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid PUT status = %d, want 400", rec.Code)
	}

	// DELETE personal server
	req = httptest.NewRequest(http.MethodDelete, "/api/native/lsp/personal/gopls?session=s1", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Servers) != 0 {
		t.Fatalf("after DELETE list = %+v", list)
	}
}

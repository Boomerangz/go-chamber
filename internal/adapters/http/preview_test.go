package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/adapters/fsys"
	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestHTTPWorkspaceFilesAndPreview(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>Hi</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "doc.pdf"), []byte("%PDF-1.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := &fakeHTTPExportRepo{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"s1": {ID: "s1", Agent: domain.AgentNative, Cwd: dir},
		},
	}
	wb := sessionio.NewWorkspaceBrowser(repo, fsys.WorkspaceBrowserFS{})
	srv := httpapi.NewServer(httpapi.Config{
		Token:     "tok",
		Workspace: wb,
	})

	// List files
	req := httptest.NewRequest(http.MethodGet, "/api/sessions/s1/files", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("files status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var list sessionio.WorkspaceList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Entries) != 2 {
		t.Fatalf("unexpected list: %+v err=%v", list, err)
	}

	// Path traversal -> 403
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/s1/files?path=../etc", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("traversal status = %d, want 403", rec.Code)
	}

	// HTML preview with sandbox CSP
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/s1/preview?path=index.html", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("html preview: code=%d hdr=%v", rec.Code, rec.Header())
	}

	// PDF preview
	req = httptest.NewRequest(http.MethodGet, "/api/sessions/s1/preview?path=doc.pdf", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/pdf" {
		t.Fatalf("pdf preview: code=%d hdr=%v", rec.Code, rec.Header())
	}
}

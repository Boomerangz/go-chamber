package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/app/sessionio"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestHTTPCompleteSessions(t *testing.T) {
	now := time.Now()
	repo := &fakeHTTPExportRepo{
		sessions: map[domain.SessionID]domain.SessionSnapshot{
			"cur": {ID: "cur", Agent: domain.AgentNative, Cwd: "/tmp/a", ActiveAt: now},
			"s1":  {ID: "s1", Agent: domain.AgentNative, Cwd: "/tmp/a", Title: "Alpha", ActiveAt: now.Add(-time.Minute)},
			"s2":  {ID: "s2", Agent: domain.AgentClaude, Cwd: "/tmp/b", Title: "Beta", ActiveAt: now},
		},
	}
	refs := sessionio.NewSessionReferences(repo, repo, repo)
	srv := httpapi.NewServer(httpapi.Config{
		Token:      "tok",
		References: refs,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/sessions/cur/complete/sessions?q=", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var cands []sessionio.SessionCandidate
	if err := json.Unmarshal(rec.Body.Bytes(), &cands); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(cands) != 2 || cands[0].ID != "s1" {
		t.Fatalf("unexpected candidates: %+v", cands)
	}
}

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestListNativeSkillsEndpoint(t *testing.T) {
	var gotCwd string
	h := NewServer(Config{
		Token: "secret",
		NativeSkills: SkillCatalogFunc(func(_ context.Context, cwd string) ([]extensions.Skill, error) {
			gotCwd = cwd
			if cwd == "" {
				return nil, nil
			}
			return []extensions.Skill{{Name: "review", Description: "Review code", Scope: "project", Source: "agents"}}, nil
		}),
	})

	// Unauthenticated request rejected.
	req := httptest.NewRequest(http.MethodGet, "/api/native/skills", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Empty list returns [] rather than null.
	req = httptest.NewRequest(http.MethodGet, "/api/native/skills", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Project string             `json:"project"`
		Skills  []extensions.Skill `json:"skills"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Skills == nil || len(body.Skills) != 0 {
		t.Fatalf("unexpected body: %s err=%v", rec.Body.String(), err)
	}

	// CWD parameter is passed through.
	req = httptest.NewRequest(http.MethodGet, "/api/native/skills?cwd=/tmp/proj", nil)
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || gotCwd != "/tmp/proj" {
		t.Fatalf("expected 200 and cwd=/tmp/proj, got %d cwd=%q", rec.Code, gotCwd)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Skills) != 1 || body.Skills[0].Name != "review" {
		t.Fatalf("unexpected skills body: %s", rec.Body.String())
	}
	_ = domain.SessionID("")
}

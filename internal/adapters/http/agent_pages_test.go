package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type stubPageRepo struct {
	pages map[string]domain.AgentPage
}

func (s *stubPageRepo) SaveAgentPage(_ context.Context, p domain.AgentPage) error {
	s.pages[p.ID] = p
	return nil
}
func (s *stubPageRepo) GetAgentPage(_ context.Context, id string) (domain.AgentPage, error) {
	p, ok := s.pages[id]
	if !ok {
		return domain.AgentPage{}, nativecore.ErrAgentPageNotFound
	}
	return p, nil
}
func (s *stubPageRepo) ListAgentPages(_ context.Context, sid domain.SessionID) ([]domain.AgentPage, error) {
	out := []domain.AgentPage{}
	for _, p := range s.pages {
		if p.SessionID == sid {
			out = append(out, p)
		}
	}
	return out, nil
}
func (s *stubPageRepo) UpdateAgentPage(_ context.Context, p domain.AgentPage) error {
	s.pages[p.ID] = p
	return nil
}

func TestAgentPagesHTTPListAndRespond(t *testing.T) {
	repo := &stubPageRepo{pages: map[string]domain.AgentPage{}}
	svc := nativecore.NewAgentPages(repo, nil, nil)
	created, err := svc.Create(t.Context(), domain.AgentPage{
		ID: "p1", SessionID: "s1", Title: "Demo Form", Kind: domain.AgentPageForm, Body: "<form/>",
	})
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(httpapi.NewServer(httpapi.Config{Token: "tok", AgentPages: svc}))
	defer srv.Close()

	// GET list
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/sessions/s1/pages", nil)
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET pages status = %v, err=%v", resp, err)
	}
	var listOut struct {
		Pages []domain.AgentPage `json:"pages"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listOut)
	_ = resp.Body.Close()
	if len(listOut.Pages) != 1 || listOut.Pages[0].ID != created.ID {
		t.Fatalf("listOut = %+v", listOut)
	}

	// POST respond
	postReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/sessions/s1/pages/p1/respond", strings.NewReader(`{"action":"submit","response":{"ok":true}}`))
	postReq.Header.Set("Authorization", "Bearer tok")
	postResp, err := http.DefaultClient.Do(postReq)
	if err != nil || postResp.StatusCode != http.StatusOK {
		t.Fatalf("POST respond status = %v, err=%v", postResp, err)
	}
	var respOut struct {
		Page domain.AgentPage `json:"page"`
	}
	_ = json.NewDecoder(postResp.Body).Decode(&respOut)
	_ = postResp.Body.Close()
	if respOut.Page.Status != domain.AgentPageSubmitted || string(respOut.Page.Response) != `{"ok":true}` {
		t.Fatalf("respOut = %+v", respOut)
	}

	// Double submit returns 409 Conflict
	dupReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/sessions/s1/pages/p1/respond", strings.NewReader(`{"action":"submit","response":{}}`))
	dupReq.Header.Set("Authorization", "Bearer tok")
	dupResp, err := http.DefaultClient.Do(dupReq)
	if err != nil || dupResp.StatusCode != http.StatusConflict {
		t.Fatalf("double submit status = %v, err=%v", dupResp, err)
	}
	_ = dupResp.Body.Close()
}

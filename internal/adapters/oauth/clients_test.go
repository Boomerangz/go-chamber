package oauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/app"
)

// The fake keeps registrations beside tokens, as the database does, so a
// reopened server is a restart.

func (s *tokens) PutClient(_ context.Context, c app.OAuthClient) error {
	if s.clients == nil {
		s.clients = map[string]app.OAuthClient{}
	}
	s.clients[c.ID] = c
	return nil
}

func (s *tokens) Client(_ context.Context, id string) (app.OAuthClient, bool, error) {
	c, ok := s.clients[id]
	return c, ok, nil
}

func (s *tokens) DeleteClient(_ context.Context, id string) error {
	delete(s.clients, id)
	return nil
}

func (s *tokens) ListClients(context.Context) ([]app.OAuthClient, error) {
	out := []app.OAuthClient{}
	for _, c := range s.clients {
		out = append(out, c)
	}
	return out, nil
}

func (s *tokens) LinkedClients(_ context.Context, now time.Time) ([]string, error) {
	var out []string
	for _, g := range s.m {
		if now.Before(g.Expires) && !slices.Contains(out, g.Client) {
			out = append(out, g.Client)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (s *tokens) DeleteClientTokens(_ context.Context, client string) error {
	for k, g := range s.m {
		if g.Client == client {
			delete(s.m, k)
		}
	}
	return nil
}

func registerClient(t *testing.T, f *fixture, name string) string {
	t.Helper()
	rec := register(f, `{"client_name":"`+name+`","redirect_uris":["`+redirect+`"]}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register = %d %s", rec.Code, rec.Body)
	}
	var reg map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &reg)
	return reg["client_id"].(string)
}

func TestRegistrationsSurviveARestart(t *testing.T) {
	f := newFixture(t)
	id := registerClient(t, f, "Agent")
	f.srv = f.open()
	tok := f.exchange(id, f.approve(id))
	if !f.valid(tok["access_token"].(string)) {
		t.Fatal("no token for a client registered before the restart")
	}
}

// Anyone may register, so a flood of registrations must not push out one
// the owner is about to approve.
func TestRegistrationFloodDoesNotEvictAPendingClient(t *testing.T) {
	f := newFixture(t)
	pending := registerClient(t, f, "Mine")
	refused := 0
	for range 200 {
		f.clock.now = f.clock.now.Add(time.Second)
		if register(f, `{"redirect_uris":["`+redirect+`"]}`).Code == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused == 0 {
		t.Fatal("200 registrations in a few minutes were all taken")
	}
	q := authorizeQuery(pending)
	if rec := f.do(httptest.NewRequest("GET", "/oauth/authorize?"+q.Encode(), nil)); rec.Code != http.StatusOK {
		t.Fatalf("pending client evicted: %d %s", rec.Code, rec.Body)
	}
	// Unlinked registrations expire, which makes room again.
	f.clock.now = f.clock.now.Add(2 * time.Hour)
	registerClient(t, f, "Later")
}

func revoke(f *fixture, form url.Values) int {
	req := httptest.NewRequest("POST", "/oauth/revoke", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return f.do(req).Code
}

func TestRevokeEndsTheClientsLink(t *testing.T) {
	f := newFixture(t)
	tok := f.exchange(cimdID, f.approve(cimdID))
	access, refresh := tok["access_token"].(string), tok["refresh_token"].(string)
	// Another client cannot revoke it, and an unknown token is no error.
	if code := revoke(f, url.Values{"token": {refresh}, "client_id": {otherID}}); code != http.StatusOK || !f.valid(access) {
		t.Fatalf("revoke by another client = %d, valid %v", code, f.valid(access))
	}
	if code := revoke(f, url.Values{"token": {"nonsense"}, "client_id": {cimdID}}); code != http.StatusOK {
		t.Fatalf("unknown token = %d", code)
	}
	if code := revoke(f, url.Values{"client_id": {cimdID}}); code != http.StatusBadRequest {
		t.Fatalf("no token = %d", code)
	}
	if code := revoke(f, url.Values{"token": {refresh}, "client_id": {cimdID}, "token_type_hint": {"refresh_token"}}); code != http.StatusOK {
		t.Fatalf("revoke = %d", code)
	}
	if f.valid(access) {
		t.Fatal("access token outlived its refresh token's revocation")
	}
	if status, _ := f.token(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {cimdID}}); status == http.StatusOK {
		t.Fatal("revoked refresh token still works")
	}
	if !f.srv.Public("/oauth/revoke") {
		t.Fatal("clients revoke without the owner's login")
	}
}

func TestOwnerListsAndUnlinksClients(t *testing.T) {
	f := newFixture(t)
	id := registerClient(t, f, "Agent")
	tok := f.exchange(id, f.approve(id))
	_ = f.exchange(cimdID, f.approve(cimdID))
	if f.srv.Public("/oauth/clients") {
		t.Fatal("the client list is open to anyone")
	}

	rec := f.do(httptest.NewRequest("GET", "/oauth/clients", nil))
	var list []struct{ ID, Name string }
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	names := map[string]string{}
	for _, c := range list {
		names[c.ID] = c.Name
	}
	if len(list) != 2 || names[id] != "Agent" || names[cimdID] == "" {
		t.Fatalf("list = %+v", list)
	}

	if rec := f.do(httptest.NewRequest("DELETE", "/oauth/clients/"+url.PathEscape(id), nil)); rec.Code != http.StatusNoContent {
		t.Fatalf("unlink = %d %s", rec.Code, rec.Body)
	}
	if f.valid(tok["access_token"].(string)) {
		t.Fatal("unlinked client keeps its token")
	}
	rec = f.do(httptest.NewRequest("GET", "/oauth/clients", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 1 || list[0].ID != cimdID {
		t.Fatalf("after unlink = %+v", list)
	}
}

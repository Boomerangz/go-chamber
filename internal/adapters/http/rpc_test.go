package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/adapters/jsonrpc"
	"github.com/igorzygin/go-chamber/internal/adapters/sdk"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeHTTPRPCSessions struct {
	sessions map[domain.SessionID]domain.SessionSnapshot
}

func (f *fakeHTTPRPCSessions) CreateSession(_ context.Context, agent domain.AgentKind, cwd string) (domain.SessionSnapshot, error) {
	s := domain.SessionSnapshot{ID: "rpc-http-1", Agent: agent, Cwd: cwd, Status: domain.StatusIdle}
	f.sessions[s.ID] = s
	return s, nil
}
func (f *fakeHTTPRPCSessions) ListSessions(_ context.Context) ([]domain.SessionSnapshot, error) {
	var out []domain.SessionSnapshot
	for _, s := range f.sessions {
		out = append(out, s)
	}
	return out, nil
}
func (f *fakeHTTPRPCSessions) GetSession(_ context.Context, id domain.SessionID) (domain.SessionSnapshot, error) {
	s, ok := f.sessions[id]
	if !ok {
		return domain.SessionSnapshot{}, app.ErrSessionNotFound
	}
	return s, nil
}
func (f *fakeHTTPRPCSessions) SetModel(_ context.Context, id domain.SessionID, model, effort string) (domain.SessionSnapshot, error) {
	s := f.sessions[id]
	s.Model, s.Effort = model, effort
	f.sessions[id] = s
	return s, nil
}
func (f *fakeHTTPRPCSessions) SetPermissionMode(_ context.Context, id domain.SessionID, mode string) (domain.SessionSnapshot, error) {
	s := f.sessions[id]
	s.PermissionMode = mode
	f.sessions[id] = s
	return s, nil
}
func (f *fakeHTTPRPCSessions) SetApprovalReviewer(_ context.Context, id domain.SessionID, r domain.ApprovalReviewer) (domain.SessionSnapshot, error) {
	s := f.sessions[id]
	s.ApprovalReviewer = r
	f.sessions[id] = s
	return s, nil
}
func (f *fakeHTTPRPCSessions) SendMessage(context.Context, domain.SessionID, string) error {
	return nil
}
func (f *fakeHTTPRPCSessions) Steer(context.Context, domain.SessionID, string) error {
	return nil
}
func (f *fakeHTTPRPCSessions) Interrupt(context.Context, domain.SessionID) error {
	return app.ErrNoRuntime
}
func (f *fakeHTTPRPCSessions) PendingRequests(context.Context) []domain.Request { return nil }
func (f *fakeHTTPRPCSessions) RespondRequest(context.Context, domain.SessionID, domain.RequestID, app.RequestAnswer) error {
	return app.ErrRequestNotFound
}

func TestHTTPRPCRoute(t *testing.T) {
	h := hub.New()
	sess := &fakeHTTPRPCSessions{sessions: make(map[domain.SessionID]domain.SessionSnapshot)}
	sdkSrv := sdk.NewServer(sess, h, sdk.Options{Version: "test", Stateless: true})

	srv := httpapi.NewServer(httpapi.Config{
		Token: "secret-tok",
		RPC:   httpapi.NewRPCHandler(sdkSrv),
	})

	// Unauthorized without bearer token
	req := httptest.NewRequest(http.MethodPost, "/api/rpc", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"session.list","params":{}}`))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status without auth = %d, want 401", rec.Code)
	}

	// Authorized session.create (stateless, no prior initialize required)
	dir := t.TempDir()
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "session.create",
		"params":  map[string]any{"agent": "native", "cwd": dir},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/rpc", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer secret-tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var resp jsonrpc.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("unexpected rpc error: %+v", resp.Error)
	}

	// shutdown and session.subscribe are rejected on HTTP
	for _, method := range []string{"shutdown", "session.subscribe"} {
		b, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  method,
			"params":  map[string]any{},
		})
		r := httptest.NewRequest(http.MethodPost, "/api/rpc", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer secret-tok")
		rc := httptest.NewRecorder()
		srv.ServeHTTP(rc, r)
		var rresp jsonrpc.Response
		if err := json.Unmarshal(rc.Body.Bytes(), &rresp); err != nil {
			t.Fatalf("unmarshal %s: %v", method, err)
		}
		if rresp.Error == nil || rresp.Error.Code != jsonrpc.CodeMethodNotFound {
			t.Fatalf("%s expected -32601, got %+v", method, rresp.Error)
		}
	}

	// Oversized body (> 1 MiB) -> 413
	big := make([]byte, (1<<20)+16)
	for i := range big {
		big[i] = 'a'
	}
	req = httptest.NewRequest(http.MethodPost, "/api/rpc", bytes.NewReader(big))
	req.Header.Set("Authorization", "Bearer secret-tok")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", rec.Code)
	}
}

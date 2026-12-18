package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type nativeHandoffFunc func(context.Context, domain.SessionID, domain.ItemID, nativecore.NativeHandoffInput) (nativecore.NativeHandoffResult, error)

func (f nativeHandoffFunc) Start(ctx context.Context, id domain.SessionID, item domain.ItemID, input nativecore.NativeHandoffInput) (nativecore.NativeHandoffResult, error) {
	return f(ctx, id, item, input)
}

func TestNativeHandoffEndpointReturnsFreshSessionOrRefusesInvalidSource(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{code: http.StatusCreated}, {err: nativecore.ErrInvalidNativeHandoff, code: http.StatusBadRequest},
		{err: app.ErrBranchExists, code: http.StatusConflict},
	} {
		service := nativeHandoffFunc(func(_ context.Context, id domain.SessionID, item domain.ItemID, input nativecore.NativeHandoffInput) (nativecore.NativeHandoffResult, error) {
			if id != "original" || item != "plan" || !input.Goal || input.Budget != 100 ||
				!input.Worktree || input.Assignment == nil || *input.Assignment != "Implement it." {
				t.Fatalf("id %q, item %q, input %+v", id, item, input)
			}
			return nativecore.NativeHandoffResult{Session: domain.SessionSnapshot{ID: "fresh"}}, tc.err
		})
		handler := NewServer(Config{Token: testToken, Static: fstest.MapFS{}, NativeHandoffs: service})
		req := httptest.NewRequest(http.MethodPost, "/api/sessions/original/handoff/plan",
			strings.NewReader(`{"assignment":"Implement it.","goal":true,"tokenBudget":100,"worktree":true}`))
		req.Header.Set("Authorization", "Bearer "+testToken)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tc.code || (tc.err == nil && !strings.Contains(res.Body.String(), `"id":"fresh"`)) {
			t.Fatalf("status %d, response %s", res.Code, res.Body)
		}
	}
}

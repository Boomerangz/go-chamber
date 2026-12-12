package codex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestPublishedVersionFollowsStablePackageUpdates(t *testing.T) {
	tests := []struct {
		status int
		body   string
		want   string
	}{
		{http.StatusServiceUnavailable, `{}`, ""},
		{http.StatusOK, `{"name":"@openai/codex","version":"0.200.0"}`, "0.200.0"},
		{http.StatusOK, `{"name":"@openai/codex","version":"0.201.0-alpha.1"}`, "0.200.0"},
		{http.StatusOK, `{"name":"other","version":"0.202.0"}`, "0.200.0"},
		{http.StatusOK, `{"name":"@openai/codex","version":"0.203.0"}`, "0.203.0"},
		{http.StatusTooManyRequests, `{}`, "0.203.0"},
	}
	var index atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/@openai%2fcodex/latest" || r.Header.Get("Authorization") != "" {
			t.Error("version lookup must use unauthenticated npm release metadata")
		}
		tc := tests[index.Load()]
		w.WriteHeader(tc.status)
		_, _ = w.Write([]byte(tc.body))
	}))
	defer srv.Close()
	source := &PublishedVersion{endpoint: srv.URL + "/@openai%2fcodex/latest"}
	for i, tc := range tests {
		index.Store(int32(i))
		if got := source.Version(context.Background()); got != tc.want {
			t.Errorf("lookup %d: got %q, want %q", i, got, tc.want)
		}
	}
}

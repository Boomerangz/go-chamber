package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

type fakeServerMonitor struct{ err error }

func (f fakeServerMonitor) Snapshot(context.Context) (domain.ServerMetrics, error) {
	return domain.ServerMetrics{Cores: 4, Processes: []domain.ProcessMetrics{}}, f.err
}
func TestServerMonitor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		monitor *fakeServerMonitor
		status  int
	}{
		{"ok", &fakeServerMonitor{}, 200}, {"failed", &fakeServerMonitor{err: errors.New("private error")}, 503}, {"disabled", nil, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{Token: testToken}
			if tc.monitor != nil {
				cfg.Monitor = tc.monitor
			}
			h := NewServer(cfg)
			rec := do(h, authed("GET", "/api/server", ""))
			if rec.Code != tc.status || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			if rec := do(h, httptest.NewRequest("GET", "/api/server", nil)); rec.Code != http.StatusUnauthorized {
				t.Fatal(rec.Code)
			}
		})
	}
}

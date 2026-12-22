package httpapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestCLIEnvSettingsRoutes(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	svc := app.NewCLIEnvSettings(store.CLIEnv())
	handler := httpapi.NewServerWithGroups(
		httpapi.AuthConfig{Token: "secret-token"},
		httpapi.NewSystemGroup(httpapi.SystemConfig{CLIEnv: svc}),
	)

	do := func(method, path, body, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Unauthenticated request fails with 401.
	if rec := do(http.MethodGet, "/api/settings/cli-env", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth GET status = %d, want 401", rec.Code)
	}

	// Initial GET returns all 4 CLI agents empty with Cache-Control: no-store.
	rec := do(http.MethodGet, "/api/settings/cli-env", "", "secret-token")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	var allResp struct {
		Agents map[domain.AgentKind][]app.CLIEnvVarView `json:"agents"`
	}
	if err := json.NewDecoder(bytes.NewReader(rec.Body.Bytes())).Decode(&allResp); err != nil {
		t.Fatal(err)
	}
	for _, a := range []domain.AgentKind{domain.AgentClaude, domain.AgentCodex, domain.AgentOpenCode, domain.AgentAntigravity} {
		if list, ok := allResp.Agents[a]; !ok || len(list) != 0 {
			t.Fatalf("initial %s = %#v (ok=%v), want []", a, list, ok)
		}
	}

	// PUT plain + secret vars for antigravity.
	putRec := do(http.MethodPut, "/api/settings/cli-env/antigravity",
		`{"variables":[{"name":"HTTPS_PROXY","value":"http://127.0.0.1:8888","secret":false},{"name":"PROXY_TOKEN","value":"super-secret","secret":true}]}`,
		"secret-token",
	)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d: %s", putRec.Code, putRec.Body.String())
	}
	if strings.Contains(putRec.Body.String(), "super-secret") {
		t.Fatalf("PUT response leaked secret value: %s", putRec.Body.String())
	}

	// Verify stored env pairs include raw secret.
	wantEnv := []string{"HTTPS_PROXY=http://127.0.0.1:8888", "PROXY_TOKEN=super-secret"}
	if got := svc.Env(domain.AgentAntigravity); !reflect.DeepEqual(got, wantEnv) {
		t.Fatalf("svc.Env(antigravity) = %#v, want %#v", got, wantEnv)
	}

	// PUT preserving existing secret without resending value.
	putRec2 := do(http.MethodPut, "/api/settings/cli-env/antigravity",
		`{"variables":[{"name":"HTTPS_PROXY","value":"http://127.0.0.1:9999","secret":false},{"name":"PROXY_TOKEN","secret":true}]}`,
		"secret-token",
	)
	if putRec2.Code != http.StatusOK {
		t.Fatalf("PUT preserve status = %d: %s", putRec2.Code, putRec2.Body.String())
	}
	wantEnv2 := []string{"HTTPS_PROXY=http://127.0.0.1:9999", "PROXY_TOKEN=super-secret"}
	if got := svc.Env(domain.AgentAntigravity); !reflect.DeepEqual(got, wantEnv2) {
		t.Fatalf("svc.Env(antigravity) after preserve = %#v, want %#v", got, wantEnv2)
	}

	// Invalid agent and invalid variable name return 400.
	if bad := do(http.MethodPut, "/api/settings/cli-env/native", `{"variables":[]}`, "secret-token"); bad.Code != http.StatusBadRequest {
		t.Fatalf("PUT native status = %d, want 400", bad.Code)
	}
	if bad := do(http.MethodPut, "/api/settings/cli-env/claude", `{"variables":[{"name":"1BAD","value":"x"}]}`, "secret-token"); bad.Code != http.StatusBadRequest {
		t.Fatalf("PUT invalid name status = %d, want 400", bad.Code)
	}
}

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

type memWebSettingsRepo struct {
	v nativecore.NativeWebSettingsValue
}

func (m *memWebSettingsRepo) GetNativeWebSettings(context.Context) (nativecore.NativeWebSettingsValue, error) {
	return m.v, nil
}
func (m *memWebSettingsRepo) SaveNativeWebSettings(_ context.Context, v nativecore.NativeWebSettingsValue) error {
	m.v = v
	return nil
}

func TestNativeWebSettingsEndpoints(t *testing.T) {
	svc := nativecore.NewNativeWebSettings(&memWebSettingsRepo{})
	h := NewServer(Config{
		Token:             "secret",
		NativeWebSettings: svc,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/native/web-settings", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPut, "/api/native/web-settings", bytes.NewBufferString(`{"enabled":true,"provider":"brave"}`))
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing credentialEnv, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPut, "/api/native/web-settings", bytes.NewBufferString(`{"enabled":true,"fetchEnabled":true,"provider":"searxng","endpoint":"http://localhost:8080"}`))
	req.Header.Set("Authorization", "Bearer secret")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var got nativecore.NativeWebSettingsValue
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.Enabled || !got.FetchEnabled || got.Endpoint != "http://localhost:8080" {
		t.Fatalf("unexpected saved body: %s err=%v", rec.Body.String(), err)
	}
}

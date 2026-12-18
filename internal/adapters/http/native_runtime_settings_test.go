package httpapi

import (
	"net/http"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

func TestNativeRuntimeSettingsPersistAndRejectInvalidLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.db")
	open := func() (*sqlite.Store, http.Handler) {
		t.Helper()
		store, err := sqlite.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		settings := nativecore.NewNativeRuntimeSettings(store.NativeRuntimeSettings())
		return store, NewServer(Config{Token: testToken, Static: fstest.MapFS{}, NativeRuntimeSettings: settings})
	}
	const route = "/api/settings/native"
	store, handler := open()
	var response struct{ TurnStepLimit int }
	requestJSONForTest(t, handler, http.MethodGet, route, "", http.StatusOK, &response)
	if response.TurnStepLimit != 100 {
		t.Fatalf("default limit = %d", response.TurnStepLimit)
	}
	requestJSONForTest(t, handler, http.MethodPut, route, `{"turnStepLimit":250}`, http.StatusOK, &response)
	if response.TurnStepLimit != 250 {
		t.Fatalf("saved limit = %d", response.TurnStepLimit)
	}
	for _, body := range []string{`{}`, `{"turnStepLimit":0}`, `{"turnStepLimit":-1}`, `{"turnStepLimit":1.5}`, `{"turnStepLimit":1001}`} {
		requestJSONForTest(t, handler, http.MethodPut, route, body, http.StatusBadRequest, nil)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	_, handler = open()
	response.TurnStepLimit = 0
	requestJSONForTest(t, handler, http.MethodGet, route, "", http.StatusOK, &response)
	if response.TurnStepLimit != 250 {
		t.Fatalf("restored limit = %d", response.TurnStepLimit)
	}
}

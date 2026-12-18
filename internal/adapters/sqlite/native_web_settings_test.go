package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/nativecore"
)

func TestNativeWebSettingsRoundTrip(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "chamber.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	svc := nativecore.NewNativeWebSettings(store.NativeWebSettings())
	got, err := svc.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.FetchEnabled || got.Provider != "brave" || got.TimeoutSeconds != 15 {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	want := nativecore.NativeWebSettingsValue{
		Enabled:             true,
		FetchEnabled:        true,
		Provider:            "searxng",
		Endpoint:            "http://localhost:8080",
		TimeoutSeconds:      20,
		FetchTimeoutSeconds: 30,
		MaxResults:          8,
	}
	if _, err := svc.Save(context.Background(), want); err != nil {
		t.Fatal(err)
	}
	got2, err := svc.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got2 != want {
		t.Fatalf("got %+v, want %+v", got2, want)
	}
}

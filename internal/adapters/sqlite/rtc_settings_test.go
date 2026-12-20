package sqlite

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestRTCSettingsSignalingPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rtc.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	want := domain.RTCSettings{
		Enabled:         true,
		ICEServers:      []domain.ICEServer{{URLs: []string{"stun:stun.example.org:3478"}}},
		Interface:       "en0",
		SignalingURL:    "https://signal.example.org",
		SignalingSecret: "s3cr3t",
	}
	if err := store.RTCSettings().SaveRTCSettings(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	got, err := store.RTCSettings().LoadRTCSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadRTCSettings() = %+v, want %+v", got, want)
	}
}

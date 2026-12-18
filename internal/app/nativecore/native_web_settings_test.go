package nativecore

import (
	"context"
	"errors"
	"testing"
)

type memoryWebSettingsRepo struct {
	val NativeWebSettingsValue
}

func (m *memoryWebSettingsRepo) GetNativeWebSettings(context.Context) (NativeWebSettingsValue, error) {
	return m.val, nil
}

func (m *memoryWebSettingsRepo) SaveNativeWebSettings(_ context.Context, v NativeWebSettingsValue) error {
	m.val = v
	return nil
}

func TestNativeWebSettingsValidationAndDefaults(t *testing.T) {
	svc := NewNativeWebSettings(&memoryWebSettingsRepo{})
	got, err := svc.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Provider != "brave" || got.TimeoutSeconds != 15 || got.FetchTimeoutSeconds != 20 || got.MaxResults != 5 || got.Enabled || got.FetchEnabled {
		t.Fatalf("unexpected defaults: %+v", got)
	}

	saved, err := svc.Save(context.Background(), NativeWebSettingsValue{
		Enabled:       true,
		FetchEnabled:  true,
		Provider:      "tavily",
		CredentialEnv: "TAVILY_API_KEY",
	})
	if err != nil {
		t.Fatalf("save failed: %v", err)
	}
	if saved.TimeoutSeconds != 15 || saved.MaxResults != 5 {
		t.Fatalf("expected defaults filled on save: %+v", saved)
	}

	invalid := []NativeWebSettingsValue{
		{Enabled: true, Provider: "unknown", CredentialEnv: "KEY"},
		{Enabled: true, Provider: "brave"},   // missing credentialEnv
		{Enabled: true, Provider: "searxng"}, // missing endpoint
		{Enabled: true, Provider: "searxng", Endpoint: "ftp://example.com"},
		{Enabled: true, Provider: "searxng", Endpoint: "https://user:pass@example.com"},
		{Provider: "brave", CredentialEnv: "not-valid-env"},
		{Provider: "brave", TimeoutSeconds: 2},
		{Provider: "brave", FetchTimeoutSeconds: 90},
		{Provider: "brave", MaxResults: 15},
	}
	for _, tc := range invalid {
		if _, err := svc.Save(context.Background(), tc); !errors.Is(err, ErrInvalidNativeWebSettings) {
			t.Fatalf("expected ErrInvalidNativeWebSettings for %+v, got %v", tc, err)
		}
	}
}

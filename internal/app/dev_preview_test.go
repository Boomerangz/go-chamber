package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestDevPreviewRegistryValidationAndLifecycle(t *testing.T) {
	ctx := t.Context()
	sessions := newMemRepo()
	s, _ := domain.NewSession("s1", domain.AgentNative, t.TempDir())
	_ = sessions.Save(ctx, s.Snapshot())

	reg := NewDevPreviewRegistry(sessions)

	// Empty initially
	got, err := reg.Get(ctx, "s1")
	if err != nil || got != nil {
		t.Fatalf("initial Get = (%+v, %v)", got, err)
	}
	if _, err := reg.Get(ctx, "missing"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("missing session Get err = %v", err)
	}

	// Reject non-loopback hosts, invalid ports, invalid paths
	badInputs := []DevPreviewInput{
		{Host: "169.254.169.254", Port: 80},
		{Host: "example.com", Port: 3000},
		{Host: "192.168.1.10", Port: 5173},
		{Host: "0.0.0.0", Port: 5173},
		{Host: "127.0.0.1", Port: 0},
		{Host: "127.0.0.1", Port: 70000},
		{Host: "127.0.0.1", Port: 5173, Path: "http://evil.test/x"},
		{Host: "127.0.0.1", Port: 5173, Path: "//evil.test/x"},
		{Host: "127.0.0.1", Port: 5173, Path: "/a\r\nb"},
	}
	for _, in := range badInputs {
		if _, err := reg.Set(ctx, "s1", in); !errors.Is(err, ErrDevPreview) {
			t.Errorf("Set(%+v) err = %v, want ErrDevPreview", in, err)
		}
	}

	// Valid localhost + IPv6 loopback
	t1, err := reg.Set(ctx, "s1", DevPreviewInput{Host: "localhost", Port: 5173, Path: "app?tab=1", Inspector: true})
	if err != nil {
		t.Fatalf("Set localhost: %v", err)
	}
	if t1.Host != "127.0.0.1" || t1.Path != "/app?tab=1" || !t1.Inspector || t1.Nonce == "" || !strings.HasPrefix(t1.ProxyURL, "/api/preview-proxy/"+t1.ID) {
		t.Fatalf("unexpected target: %+v", t1)
	}
	if found, ok := reg.Lookup(t1.ID); !ok || found.ID != t1.ID {
		t.Fatalf("Lookup failed: %+v, %v", found, ok)
	}

	// Replacing session target invalidates previous ID
	t2, err := reg.Set(ctx, "s1", DevPreviewInput{Host: "[::1]", Port: 3000})
	if err != nil {
		t.Fatalf("Set ::1: %v", err)
	}
	if t2.Host != "::1" || t2.Path != "/" {
		t.Fatalf("unexpected t2: %+v", t2)
	}
	if _, ok := reg.Lookup(t1.ID); ok {
		t.Fatal("previous target ID should be evicted on replace")
	}
	if cur, err := reg.Get(ctx, "s1"); err != nil || cur == nil || cur.ID != t2.ID {
		t.Fatalf("Get after replace = (%+v, %v)", cur, err)
	}

	// Delete cleans both maps
	if err := reg.Delete(ctx, "s1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := reg.Lookup(t2.ID); ok {
		t.Fatal("target still in Lookup after Delete")
	}
	if cur, err := reg.Get(ctx, "s1"); err != nil || cur != nil {
		t.Fatalf("Get after Delete = (%+v, %v)", cur, err)
	}
	if _, err := reg.Set(ctx, "missing", DevPreviewInput{Port: 3000}); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("Set missing session err = %v", err)
	}
	if err := reg.Delete(ctx, "missing"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("Delete missing session err = %v", err)
	}
}

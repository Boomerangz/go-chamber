package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnnounceShowsTheTokenOnlyWhereItIsSafe(t *testing.T) {
	const url, token, file = "127.0.0.1:7777", "secret", "/data/token"
	for _, c := range []struct {
		name            string
		fresh, terminal bool
		withToken       bool
	}{
		{"just created", true, false, true},
		{"a terminal", false, true, true},
		{"a log", false, false, false},
	} {
		var b strings.Builder
		announce(&b, url, token, file, c.fresh, c.terminal)
		got := b.String()
		if strings.Contains(got, token) != c.withToken {
			t.Fatalf("%s: %q", c.name, got)
		}
		if !strings.Contains(got, "http://127.0.0.1:7777/") {
			t.Fatalf("%s: no URL in %q", c.name, got)
		}
		if !c.withToken && !strings.Contains(got, file) {
			t.Fatalf("%s: does not say where the token is: %q", c.name, got)
		}
	}
}

func TestTokenFileSaysWhenItWasCreated(t *testing.T) {
	p := filepath.Join(t.TempDir(), "token")
	a, fresh, err := tokenFile(p)
	if err != nil || !fresh || len(a) != 64 {
		t.Fatalf("first: %q %v %v", a, fresh, err)
	}
	b, fresh, err := tokenFile(p)
	if err != nil || fresh || a != b {
		t.Fatalf("second: %q %v %v", b, fresh, err)
	}
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
}

func TestExposedWithoutTLS(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:7777": false,
		"[::1]:7777":     false,
		"localhost:7777": false,
		"0.0.0.0:7777":   true,
		":7777":          true,
		"[::]:7777":      true,
		"192.168.1.5:80": true,
		"example.com:80": true,
	} {
		if got := exposedWithoutTLS(addr); got != want {
			t.Errorf("%s: %v, want %v", addr, got, want)
		}
	}
}

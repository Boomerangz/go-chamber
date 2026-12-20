package remoteclient

import (
	"errors"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestServerProfileValidationAndDefaults(t *testing.T) {
	valid := []ServerProfile{
		{Name: "home", URL: "https://home.example.com"},
		{Name: "local", URL: "http://127.0.0.1:7777", Transport: TransportHTTP},
		{Name: "nat", SignalingURL: "https://sig.example.com", Transport: TransportWebRTC},
		{Name: "both", URL: "https://home.example.com", SignalingURL: "wss://sig.example.com", Transport: TransportAuto, Signaling: SignalingAuto, DefaultAgent: domain.AgentClaude},
	}
	for _, p := range valid {
		if err := p.Validate(); err != nil {
			t.Errorf("Validate(%+v) unexpected error: %v", p, err)
		}
	}

	if got := (ServerProfile{SignalingURL: "https://sig.example.com"}).EffectiveSignaling(); got != SignalingRendezvous {
		t.Fatalf("URL-less signaling default = %q, want rendezvous", got)
	}
	if got := (ServerProfile{URL: "https://h.example.com"}).EffectiveTransport(); got != TransportAuto {
		t.Fatalf("default transport = %q, want auto", got)
	}
	if got := (ServerProfile{}).EffectiveWebRTCTimeout(); got != DefaultWebRTCTimeout {
		t.Fatalf("default timeout = %v, want %v", got, DefaultWebRTCTimeout)
	}
	if got := (ServerProfile{WebRTCTimeout: 5 * time.Second}).EffectiveWebRTCTimeout(); got != 5*time.Second {
		t.Fatalf("custom timeout = %v", got)
	}

	invalid := []ServerProfile{
		{Name: ""},
		{Name: "empty"},
		{Name: "badurl", URL: "ftp://x"},
		{Name: "badsig", SignalingURL: "ftp://x"},
		{Name: "badtr", URL: "https://x", Transport: "carrier-pigeon"},
		{Name: "badsigmode", URL: "https://x", Signaling: "smoke"},
		{Name: "httpnourl", SignalingURL: "https://sig", Transport: TransportHTTP},
		{Name: "directnourl", SignalingURL: "https://sig", Signaling: SignalingDirect},
		{Name: "rendnosig", URL: "https://x", Signaling: SignalingRendezvous},
		{Name: "badagent", URL: "https://x", DefaultAgent: "unknown"},
	}
	for _, p := range invalid {
		if err := p.Validate(); !errors.Is(err, ErrInvalidConfig) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidConfig", p, err)
		}
	}
}

func TestConfigResolveUpsertRemoveAndState(t *testing.T) {
	var cfg Config
	if _, err := cfg.ResolveServer("", LocalState{}); !errors.Is(err, ErrServerNotFound) {
		t.Fatalf("empty resolve = %v, want ErrServerNotFound", err)
	}
	if err := cfg.UpsertServer(ServerProfile{Name: "home", URL: "https://home.example.com"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.UpsertServer(ServerProfile{Name: "work", URL: "https://work.example.com"}); err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultServer != "home" {
		t.Fatalf("DefaultServer = %q, want home", cfg.DefaultServer)
	}

	var st LocalState
	st.RecordSession("work", "/repo/a", "s1")
	st.RecordFolder("work", "/repo/b")
	st.RecordFolder("work", "/repo/a")
	if len(st.Servers["work"].RecentDirs) != 2 || st.Servers["work"].RecentDirs[0] != "/repo/a" {
		t.Fatalf("RecentDirs = %v", st.Servers["work"].RecentDirs)
	}

	// Explicit wins, then LastServer, then DefaultServer, then alphabetical.
	p, err := cfg.ResolveServer("home", st)
	if err != nil || p.Name != "home" {
		t.Fatalf("explicit resolve = %+v %v", p, err)
	}
	p, err = cfg.ResolveServer("", st)
	if err != nil || p.Name != "work" {
		t.Fatalf("state resolve = %+v %v", p, err)
	}
	p, err = cfg.ResolveServer("", LocalState{})
	if err != nil || p.Name != "home" {
		t.Fatalf("default resolve = %+v %v", p, err)
	}
	cfg.DefaultServer = ""
	p, err = cfg.ResolveServer("", LocalState{})
	if err != nil || p.Name != "home" {
		t.Fatalf("fallback alphabetical resolve = %+v %v", p, err)
	}

	cfg.DefaultServer = "home"
	if err := cfg.RemoveServer("home"); err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultServer != "work" {
		t.Fatalf("DefaultServer after remove = %q, want work", cfg.DefaultServer)
	}
	if err := cfg.RemoveServer("missing"); !errors.Is(err, ErrServerNotFound) {
		t.Fatalf("remove missing = %v", err)
	}
	if err := cfg.RemoveServer("work"); err != nil || cfg.DefaultServer != "" {
		t.Fatalf("remove last: err=%v default=%q", err, cfg.DefaultServer)
	}
}

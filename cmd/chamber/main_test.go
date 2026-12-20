package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/hub"
	"github.com/igorzygin/go-chamber/internal/adapters/remotetransport"
	"github.com/igorzygin/go-chamber/internal/adapters/tui"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type fixedRTC struct{ s domain.RTCSettings }

func (f fixedRTC) LoadRTCSettings(context.Context) (domain.RTCSettings, error) { return f.s, nil }
func (fixedRTC) SaveRTCSettings(context.Context, domain.RTCSettings) error     { return nil }

type stubReader map[string][]app.FolderEntry

func (s stubReader) ReadFolder(dir string) ([]app.FolderEntry, error) { return s[dir], nil }

func TestChamberServerSubcommandsAndLiveTest(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")

	events := hub.New()
	h := httpapi.NewServer(httpapi.Config{
		Token:       "cli-test-token",
		Events:      events,
		Folders:     app.NewFolders(app.FoldersConfig{Home: "/home/u", Reader: stubReader{"/home/u": {{Name: "app", Repo: true}}}}),
		RTCSettings: fixedRTC{domain.RTCSettings{Enabled: true}},
	})
	ts := httptest.NewServer(h)
	defer ts.Close()

	dialer := remotetransport.Dialer{Opts: remotetransport.DialerOptions{
		HTTPClient:      ts.Client(),
		IncludeLoopback: true,
	}}

	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := execute(args, &out, &errOut, func(tui.Options) error { return nil }, dialer)
		return code, out.String(), errOut.String()
	}

	// Add server.
	code, out, errOut := run("server", "add", "home", "-config", cfgPath, "-url", ts.URL, "-token", "cli-test-token", "-transport", "auto", "-default")
	if code != 0 || !strings.Contains(out, `saved server "home"`) {
		t.Fatalf("add failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// List server.
	code, out, errOut = run("server", "list", "-config", cfgPath)
	if code != 0 || !strings.Contains(out, "* home") {
		t.Fatalf("list failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Set default.
	code, out, errOut = run("server", "default", "home", "-config", cfgPath)
	if code != 0 || !strings.Contains(out, "default server set") {
		t.Fatalf("default failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Live connectivity + WebRTC diagnostic test against real server!
	code, out, errOut = run("server", "test", "home", "-config", cfgPath)
	if code != 0 || !strings.Contains(out, "ok: home") || !strings.Contains(out, "transport: webrtc") {
		t.Fatalf("server test failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Interactive flag parsing passes through to TUI runner.
	var captured tui.Options
	var out2, err2 bytes.Buffer
	code = execute([]string{"-config", cfgPath, "-s", "home", "-d", "/home/u/app", "-last", "-transport", "webrtc"}, &out2, &err2, func(o tui.Options) error {
		captured = o
		return nil
	}, dialer)
	if code != 0 || captured.Server != "home" || captured.Dir != "/home/u/app" || !captured.Last || captured.TransportOverride != remoteclient.TransportWebRTC {
		t.Fatalf("tui flags: code=%d captured=%+v err=%s", code, captured, err2.String())
	}

	// Remove server.
	code, out, errOut = run("server", "remove", "home", "-config", cfgPath)
	if code != 0 || !strings.Contains(out, "removed server") {
		t.Fatalf("remove failed: code=%d out=%q err=%q", code, out, errOut)
	}
}

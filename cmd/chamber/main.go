// Command chamber is the lightweight standalone remote TUI/CLI client for
// go-chamber servers. It never imports SQLite, server runtimes, or web assets.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/igorzygin/go-chamber/internal/adapters/chambercfg"
	"github.com/igorzygin/go-chamber/internal/adapters/remotetransport"
	"github.com/igorzygin/go-chamber/internal/adapters/tui"
	"github.com/igorzygin/go-chamber/internal/app/remoteclient"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func main() {
	code := execute(os.Args[1:], os.Stdout, os.Stderr, tui.Run, remotetransport.Dialer{})
	if code != 0 {
		os.Exit(code)
	}
}

type tuiRunner func(tui.Options) error

func execute(args []string, stdout, stderr io.Writer, runTUI tuiRunner, dialer remoteclient.Dialer) int {
	if len(args) > 0 && args[0] == "server" {
		return runServerCommand(args[1:], stdout, stderr, dialer)
	}

	fl := flag.NewFlagSet("chamber", flag.ContinueOnError)
	fl.SetOutput(stderr)
	configPath := fl.String("config", "", "path to chamber config.yaml")
	serverName := fl.String("server", "", "configured server profile name")
	fl.StringVar(serverName, "s", "", "shorthand for -server")
	dir := fl.String("dir", "", "remote directory path (opens Session Picker for dir)")
	fl.StringVar(dir, "d", "", "shorthand for -dir")
	sessionID := fl.String("session", "", "remote session ID to attach directly")
	last := fl.Bool("last", false, "resume the last active server and session")
	fl.BoolVar(last, "l", false, "shorthand for -last")
	newSess := fl.Bool("new", false, "create a new session in -dir and attach immediately")
	agent := fl.String("agent", "", "agent for -new (claude, codex, opencode, antigravity, native)")
	model := fl.String("model", "", "model override for -new")
	effort := fl.String("effort", "", "reasoning effort override for -new")
	mode := fl.String("mode", "", "permission mode override for -new")
	transport := fl.String("transport", "", "one-off transport override (auto, webrtc, http)")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	trMode := remoteclient.TransportMode(strings.TrimSpace(*transport))
	if !trMode.Valid() {
		_, _ = fmt.Fprintf(stderr, "chamber: invalid -transport %q (expected auto, webrtc, or http)\n", *transport)
		return 2
	}
	agentKind := domain.AgentKind(strings.TrimSpace(*agent))
	if agentKind != "" && !agentKind.Valid() {
		_, _ = fmt.Fprintf(stderr, "chamber: invalid -agent %q\n", *agent)
		return 2
	}

	store, err := chambercfg.DefaultStore(*configPath)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "chamber:", err)
		return 1
	}

	if err := runTUI(tui.Options{
		Store:             store,
		Dialer:            dialer,
		Server:            strings.TrimSpace(*serverName),
		Dir:               strings.TrimSpace(*dir),
		SessionID:         domain.SessionID(strings.TrimSpace(*sessionID)),
		Last:              *last,
		NewSession:        *newSess,
		Agent:             agentKind,
		Model:             strings.TrimSpace(*model),
		Effort:            strings.TrimSpace(*effort),
		PermissionMode:    strings.TrimSpace(*mode),
		TransportOverride: trMode,
	}); err != nil {
		_, _ = fmt.Fprintln(stderr, "chamber:", err)
		return 1
	}
	return 0
}

func runServerCommand(args []string, stdout, stderr io.Writer, dialer remoteclient.Dialer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: chamber server <list|add|remove|default|test> [flags]")
		return 2
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list":
		fl := flag.NewFlagSet("chamber server list", flag.ContinueOnError)
		fl.SetOutput(stderr)
		cfgPath := fl.String("config", "", "path to chamber config.yaml")
		if err := fl.Parse(rest); err != nil {
			return 2
		}
		store, err := chambercfg.DefaultStore(*cfgPath)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		cfg, err := store.LoadConfig()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		names := cfg.ServerNames()
		if len(names) == 0 {
			_, _ = fmt.Fprintln(stdout, "No servers configured. Run 'chamber server add <name> ...' or start 'chamber'.")
			return 0
		}
		for _, name := range names {
			p := cfg.Servers[name]
			star := " "
			if name == cfg.DefaultServer {
				star = "*"
			}
			target := p.URL
			if target == "" {
				target = "rendezvous:" + p.SignalingURL
			}
			_, _ = fmt.Fprintf(stdout, "%s %-16s  transport=%-6s  signaling=%-10s  %s\n",
				star, name, p.EffectiveTransport(), p.EffectiveSignaling(), target)
		}
		return 0

	case "add":
		fl := flag.NewFlagSet("chamber server add", flag.ContinueOnError)
		fl.SetOutput(stderr)
		cfgPath := fl.String("config", "", "path to chamber config.yaml")
		urlVal := fl.String("url", "", "go-chamber HTTP(S) URL")
		token := fl.String("token", "", "access token")
		tokenEnv := fl.String("token-env", "", "env var containing access token")
		tokenFile := fl.String("token-file", "", "file containing access token")
		transport := fl.String("transport", "auto", "transport mode: auto, webrtc, or http")
		signaling := fl.String("signaling", "", "signaling mode: auto, direct, or rendezvous")
		sigURL := fl.String("signaling-url", "", "optional external zero-trust rendezvous URL")
		sigSecret := fl.String("signaling-secret", "", "optional rendezvous shared secret (defaults to server token)")
		iface := fl.String("interface", "", "optional local network interface for WebRTC UDP sockets")
		defAgent := fl.String("default-agent", "", "default agent for new sessions")
		setDefault := fl.Bool("default", false, "make this server the default")
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			_, _ = fmt.Fprintln(stderr, "usage: chamber server add <name> [-url ...] [-token ...|-token-file ...|-token-env ...] [-transport auto|webrtc|http] [-signaling-url ...]")
			return 2
		}
		name := rest[0]
		if err := fl.Parse(rest[1:]); err != nil {
			return 2
		}
		store, err := chambercfg.DefaultStore(*cfgPath)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		cfg, err := store.LoadConfig()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		p := remoteclient.ServerProfile{
			Name:            name,
			URL:             strings.TrimSpace(*urlVal),
			Token:           strings.TrimSpace(*token),
			TokenEnv:        strings.TrimSpace(*tokenEnv),
			TokenFile:       strings.TrimSpace(*tokenFile),
			Transport:       remoteclient.TransportMode(strings.TrimSpace(*transport)),
			Signaling:       remoteclient.SignalingMode(strings.TrimSpace(*signaling)),
			SignalingURL:    strings.TrimSpace(*sigURL),
			SignalingSecret: strings.TrimSpace(*sigSecret),
			Interface:       strings.TrimSpace(*iface),
			DefaultAgent:    domain.AgentKind(strings.TrimSpace(*defAgent)),
		}
		if err := cfg.UpsertServer(p); err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 2
		}
		if *setDefault {
			cfg.DefaultServer = name
		}
		if err := store.SaveConfig(cfg); err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "saved server %q (%s)\n", name, store.ConfigPath)
		return 0

	case "remove":
		fl := flag.NewFlagSet("chamber server remove", flag.ContinueOnError)
		fl.SetOutput(stderr)
		cfgPath := fl.String("config", "", "path to chamber config.yaml")
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			_, _ = fmt.Fprintln(stderr, "usage: chamber server remove <name>")
			return 2
		}
		name := rest[0]
		if err := fl.Parse(rest[1:]); err != nil {
			return 2
		}
		store, err := chambercfg.DefaultStore(*cfgPath)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		cfg, err := store.LoadConfig()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		if err := cfg.RemoveServer(name); err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		if err := store.SaveConfig(cfg); err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "removed server %q\n", name)
		return 0

	case "default":
		fl := flag.NewFlagSet("chamber server default", flag.ContinueOnError)
		fl.SetOutput(stderr)
		cfgPath := fl.String("config", "", "path to chamber config.yaml")
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			_, _ = fmt.Fprintln(stderr, "usage: chamber server default <name>")
			return 2
		}
		name := rest[0]
		if err := fl.Parse(rest[1:]); err != nil {
			return 2
		}
		store, err := chambercfg.DefaultStore(*cfgPath)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		cfg, err := store.LoadConfig()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		if _, err := cfg.GetServer(name); err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		cfg.DefaultServer = name
		if err := store.SaveConfig(cfg); err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "default server set to %q\n", name)
		return 0

	case "test":
		fl := flag.NewFlagSet("chamber server test", flag.ContinueOnError)
		fl.SetOutput(stderr)
		cfgPath := fl.String("config", "", "path to chamber config.yaml")
		transport := fl.String("transport", "", "override transport mode (auto, webrtc, http)")
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			_, _ = fmt.Fprintln(stderr, "usage: chamber server test <name> [-transport auto|webrtc|http]")
			return 2
		}
		name := rest[0]
		if err := fl.Parse(rest[1:]); err != nil {
			return 2
		}
		store, err := chambercfg.DefaultStore(*cfgPath)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		cfg, err := store.LoadConfig()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		p, err := cfg.GetServer(name)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		if *transport != "" {
			p.Transport = remoteclient.TransportMode(*transport)
		}
		tok, err := store.ResolveToken(p)
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "chamber:", err)
			return 1
		}
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), p.EffectiveWebRTCTimeout()+10*time.Second)
		defer cancel()
		b, err := dialer.Connect(ctx, p, tok)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "connect failed (%s): %v\n", time.Since(start).Round(time.Millisecond), err)
			return 1
		}
		defer func() { _ = b.Close() }()
		if err := b.Health(ctx); err != nil {
			_, _ = fmt.Fprintf(stderr, "health check failed: %v\n", err)
			return 1
		}
		folders, ferr := b.ListFolders(ctx, "", false)
		sessions, serr := b.ListSessions(ctx)
		st := b.Status()
		_, _ = fmt.Fprintf(stdout, "ok: %s\n", name)
		_, _ = fmt.Fprintf(stdout, "  connect:   %s\n", time.Since(start).Round(time.Millisecond))
		_, _ = fmt.Fprintf(stdout, "  transport: %s (mode=%s, route=%s, proto=%s, signaling=%s)\n",
			st.Active, st.Mode, st.Route, st.Protocol, st.SignalingUsed)
		if ferr == nil {
			_, _ = fmt.Fprintf(stdout, "  home:      %s (%d folders)\n", folders.Home, len(folders.Folders))
		}
		if serr == nil {
			_, _ = fmt.Fprintf(stdout, "  sessions:  %d\n", len(sessions))
		}
		return 0

	default:
		_, _ = fmt.Fprintf(stderr, "chamber server: unknown subcommand %q (expected list, add, remove, default, or test)\n", sub)
		return 2
	}
}

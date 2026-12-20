// Command go-chamber serves the web UI for Claude Code and Codex sessions.
// It is the composition root: the only place where adapters meet the app.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	httpapi "github.com/igorzygin/go-chamber/internal/adapters/http"
	"github.com/igorzygin/go-chamber/internal/adapters/pty"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/terminal"
)

// Hash once at startup: rebuilding the file under a running server must not
// advertise a version it isn't serving yet.
func executableVersion() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := execute(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	if code != 0 {
		os.Exit(code)
	}
}

func execute(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		if err := serve(ctx, args, stdout); err != nil {
			_, _ = fmt.Fprintln(stderr, "go-chamber:", err)
			return 1
		}
		return 0
	}
	switch args[0] {
	case "serve":
		if err := serve(ctx, args[1:], stdout); err != nil {
			_, _ = fmt.Fprintln(stderr, "go-chamber:", err)
			return 1
		}
		return 0
	case "run":
		return runHeadlessCommand(ctx, args[1:], stdin, stdout, stderr)
	case "acp":
		return runACPCommand(ctx, args[1:], stdin, stdout, stderr)
	case "rpc":
		return runRPCCommand(ctx, args[1:], stdin, stdout, stderr)
	case "signal":
		return runSignalCommand(ctx, args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "go-chamber: unknown subcommand %q (expected serve, run, acp, rpc, or signal)\n", args[0])
		return 2
	}
}

// run preserves the legacy serve entry point for existing tests.
func run(ctx context.Context, args []string, out io.Writer) error {
	return serve(ctx, args, out)
}

func loadOrCreateToken(path string) (string, error) {
	t, _, err := tokenFile(path)
	return t, err
}

func claudeProjects(home string) string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "projects")
	}
	return filepath.Join(home, ".claude", "projects")
}

var (
	_ httpapi.SessionRenamer  = (*app.Manager)(nil)
	_ httpapi.SessionWatcher  = (*app.Manager)(nil)
	_ httpapi.PresenceTracker = (*app.Presence)(nil)
	_ httpapi.TerminalRenamer = (*terminal.Terminals)(nil)
)

func shellFactory(useTmux bool, dataDir string) terminal.PTYFactory {
	if !useTmux {
		return pty.Factory{}
	}
	for _, bin := range []string{"tmux", "/opt/homebrew/bin/tmux", "/usr/local/bin/tmux"} {
		if path, err := exec.LookPath(bin); err == nil {
			abs, _ := filepath.Abs(dataDir)
			sum := sha256.Sum256([]byte(abs))
			_, _ = fmt.Fprintln(os.Stderr, "terminals: persistent via", path)
			return pty.Tmux{Bin: path, Socket: "go-chamber-" + hex.EncodeToString(sum[:4])}
		}
	}
	_, _ = fmt.Fprintln(os.Stderr, "terminals: tmux not found, shells end with the server")
	return pty.Factory{}
}

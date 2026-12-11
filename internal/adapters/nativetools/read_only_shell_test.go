package nativetools

import (
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func runReadOnlyShell(t *testing.T, cwd, command string) (string, error) {
	t.Helper()
	args, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		t.Fatal(err)
	}
	return (&Tools{Cwd: cwd}).ExecuteReadOnlyShell(t.Context(), domain.ModelToolCall{Name: "bash", Arguments: args})
}

func TestReadOnlyShellDiffInLinkedWorktree(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS sandbox")
	}
	repo := t.TempDir()
	worktree := filepath.Join(t.TempDir(), "linked")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = repo
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "file.txt")
	git("-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false", "commit", "-qm", "base")
	git("worktree", "add", "-q", "--detach", worktree)
	if err := os.WriteFile(filepath.Join(worktree, "file.txt"), []byte("after\n"), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := runReadOnlyShell(t, worktree, "git status --short && git diff | grep -F '+after'")
	if err != nil || !strings.Contains(output, " M file.txt") || !strings.Contains(output, "+after") {
		t.Fatalf("read-only Git commands: %v: %s", err, output)
	}
}

func TestReadOnlyShellDeniesWritesAndNetwork(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS sandbox")
	}
	cwd := t.TempDir()
	t.Setenv("NATIVE_SHELL_TEST_SECRET", "secret")
	srv := httptest.NewServer(nil)
	t.Cleanup(srv.Close)
	socketDir, err := os.MkdirTemp("/tmp", "native-shell-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(socketDir) })
	socketPath := filepath.Join(socketDir, "local.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	output, err := runReadOnlyShell(t, cwd, `test -z "$NATIVE_SHELL_TEST_SECRET" || exit 1
if printf new > direct.txt; then exit 2; fi
if /bin/bash -c 'printf new > child.txt'; then exit 3; fi
if /usr/bin/curl -sS --noproxy '*' --connect-timeout 2 `+srv.URL+`; then exit 4; fi
if /usr/bin/nc -z -U -w 2 `+socketPath+`; then exit 5; fi
printf 'sandbox enforced'`)
	if err != nil || !strings.Contains(output, "sandbox enforced") {
		t.Fatalf("sandbox restrictions: %v: %s", err, output)
	}
	for _, name := range []string{"direct.txt", "child.txt"} {
		if _, err := os.Stat(filepath.Join(cwd, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("sandbox write to %s: stat error = %v", name, err)
		}
	}
}

func TestReadOnlyShellUnavailableDoesNotRunCommand(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("negative test on unsupported platforms")
	}
	cwd := t.TempDir()
	output, err := runReadOnlyShell(t, cwd, "printf new > forbidden.txt")
	if err == nil || !strings.Contains(err.Error(), "sandbox is unavailable") || output != "" {
		t.Fatalf("unexpected sandbox result: %v: %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(cwd, "forbidden.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sandbox fallback wrote forbidden.txt: stat error = %v", err)
	}
}

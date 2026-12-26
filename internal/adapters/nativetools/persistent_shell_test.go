package nativetools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/dsx/internal/domain"
)

func bashCall(cmd string, timeout int) domain.ModelToolCall {
	args := map[string]any{"command": cmd}
	if timeout > 0 {
		args["timeout"] = timeout
	}
	raw, _ := json.Marshal(args)
	return domain.ModelToolCall{Name: "bash", Arguments: raw}
}

func TestPersistentShellStateExitTimeoutAndToggle(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0755); err != nil {
		t.Fatal(err)
	}

	enabled := true
	tools := &Tools{
		Cwd: dir,
		UsePersistentShell: func(context.Context) (bool, error) {
			return enabled, nil
		},
	}
	defer func() { _ = tools.Close() }()

	// 1. cd + export + function persist across calls.
	if _, err := tools.Execute(context.Background(), bashCall("cd sub && export MY_VAR=hello && myfn() { echo \"fn:$MY_VAR\"; }", 0)); err != nil {
		t.Fatalf("first persistent bash failed: %v", err)
	}
	out, err := tools.Execute(context.Background(), bashCall("pwd && myfn", 0))
	if err != nil {
		t.Fatalf("second persistent bash failed: %v", err)
	}
	if !strings.Contains(out, "sub") || !strings.Contains(out, "fn:hello") {
		t.Fatalf("state did not persist: %q", out)
	}

	// 2. Non-zero exit code returns error with ExitCode() == 7, shell stays alive.
	if _, err := tools.Execute(context.Background(), bashCall("exit_test() { return 7; }; exit_test", 0)); err == nil {
		t.Fatal("expected non-zero exit error")
	}
	out2, err := tools.Execute(context.Background(), bashCall("echo $MY_VAR", 0))
	if err != nil || strings.TrimSpace(out2) != "hello" {
		t.Fatalf("shell should stay alive after function return: %q %v", out2, err)
	}

	// 3. Stdin is /dev/null (cat does not eat marker stream).
	outCat, err := tools.Execute(context.Background(), bashCall("cat", 0))
	if err != nil || outCat != "" {
		t.Fatalf("cat should see EOF immediately: %q %v", outCat, err)
	}

	// 4. Explicit `exit 3` resets shell.
	if _, err := tools.Execute(context.Background(), bashCall("exit 3", 0)); err == nil || !strings.Contains(err.Error(), "shell exited") {
		t.Fatalf("expected shell exited error, got %v", err)
	}
	outAfterReset, err := tools.Execute(context.Background(), bashCall("echo \"var=$MY_VAR\" && pwd", 0))
	if err != nil || strings.Contains(outAfterReset, "var=hello") {
		t.Fatalf("expected fresh shell after exit, got %q %v", outAfterReset, err)
	}

	// 5. Timeout kills process group and resets shell.
	if _, err := tools.Execute(context.Background(), bashCall("sleep 5", 1)); err == nil {
		t.Fatal("expected timeout error")
	}

	// 6. Disabling setting closes persistent shell and reverts to one-shot.
	enabled = false
	outOneShot, err := tools.Execute(context.Background(), bashCall("echo ok", 0))
	if err != nil || strings.TrimSpace(outOneShot) != "ok" {
		t.Fatalf("one-shot fallback failed: %q %v", outOneShot, err)
	}
}

func TestPersistentShellOutputWithoutTrailingNewline(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{
		Cwd:                dir,
		UsePersistentShell: func(context.Context) (bool, error) { return true, nil },
	}
	defer func() { _ = tools.Close() }()

	out, err := tools.Execute(context.Background(), bashCall("printf 'hello-no-nl'", 5))
	if err != nil {
		t.Fatalf("printf without newline failed: %v (out=%q)", err, out)
	}
	if out != "hello-no-nl" {
		t.Fatalf("out = %q, want %q", out, "hello-no-nl")
	}
}

func TestPersistentShellMarkerAcross32KiBBoundary(t *testing.T) {
	dir := t.TempDir()
	tools := &Tools{
		Cwd:                dir,
		UsePersistentShell: func(context.Context) (bool, error) { return true, nil },
	}
	defer func() { _ = tools.Close() }()

	// 32760 bytes without trailing newline forces the end marker to span a 32 KiB ReadSlice boundary.
	out, err := tools.Execute(context.Background(), bashCall("printf '%032760d' 1", 5))
	if err != nil {
		t.Fatalf("32KiB boundary command failed: %v (len=%d)", err, len(out))
	}
	if !strings.HasSuffix(out, "00001") {
		t.Fatalf("unexpected output suffix: len=%d", len(out))
	}
}

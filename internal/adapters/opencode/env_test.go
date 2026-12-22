package opencode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFactoryEnvSourceAndRecycleIdle(t *testing.T) {
	fakeBin := filepath.Join(t.TempDir(), "fakeopencode")
	if out, err := exec.Command("go", "build", "-o", fakeBin, "../../../testutil/fakeopencode").CombinedOutput(); err != nil {
		t.Fatalf("build fakeopencode: %v\n%s", err, out)
	}
	envLog := filepath.Join(t.TempDir(), "env.log")
	wrapper := filepath.Join(t.TempDir(), "opencode-wrap")
	script := "#!/bin/sh\nprintf '%s:%s\\n' \"$CUSTOM_OPENCODE_VAR\" \"$OPENCODE_SERVER_USERNAME\" >> \"" + envLog + "\"\nexec \"" + fakeBin + "\" \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	val := "alpha"
	f := &Factory{
		Binary: wrapper,
		Env:    []string{"FAKEOPENCODE_DATA=" + t.TempDir()},
		EnvSource: func() []string {
			return []string{"CUSTOM_OPENCODE_VAR=" + val}
		},
		InitTimeout: 5 * time.Second,
	}
	t.Cleanup(func() { _ = f.Close() })

	if _, err := f.ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	val = "beta"
	f.RecycleIdle()
	if _, err := f.ensure(context.Background()); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	if !strings.Contains(got, "alpha:opencode\n") || !strings.Contains(got, "beta:opencode\n") {
		t.Fatalf("unexpected env log:\n%s", got)
	}
}

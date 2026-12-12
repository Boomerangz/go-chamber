package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestClientVersionFollowsCLIReplacement(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "codex")
	f := &Factory{Binary: binary}
	ctx := context.Background()
	if version := f.ClientVersion(ctx); version != "" {
		t.Fatalf("missing CLI returned %q", version)
	}
	for _, tc := range []struct{ output, want string }{
		{"codex-cli 0.177.3", "0.177.3"},
		{"codex-cli 0.179.0-alpha.2", "0.179.0"},
		{"other-cli 0.180.0", ""},
	} {
		script := "#!/bin/sh\n[ \"$1\" = \"--version\" ] || exit 1\nprintf '%s\\n' '" + tc.output + "'\n"
		if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		if version := f.ClientVersion(ctx); version != tc.want {
			t.Fatalf("got %q from %q, want %q", version, tc.output, tc.want)
		}
	}
}

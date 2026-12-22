package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestFactoryAndTitlerPassEnvSourceAndInvalidateCache(t *testing.T) {
	dir := t.TempDir()
	envLog := filepath.Join(dir, "env.log")
	bin := filepath.Join(dir, "claude")
	script := `#!/bin/sh
printf '%s\n' "$CUSTOM_CLAUDE_VAR" >> "` + envLog + `"
for arg in "$@"; do
  if [ "$arg" = "haiku" ]; then
    printf 'Короткое имя\n'
    exit 0
  fi
done
read -r _line
printf '{"type":"control_response","response":{"request_id":"gc-commands","response":{"commands":[{"name":"compact","description":"Compact"}]}}}\n'
read -r _eof
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	current := "v1"
	f := &Factory{
		Binary: bin,
		EnvSource: func() []string {
			return []string{"CUSTOM_CLAUDE_VAR=" + current}
		},
	}
	cwd := t.TempDir()
	if _, err := f.Commands(context.Background(), domain.AgentClaude, cwd); err != nil {
		t.Fatal(err)
	}
	current = "v2"
	f.InvalidateEnv()
	if _, err := f.Commands(context.Background(), domain.AgentClaude, cwd); err != nil {
		t.Fatal(err)
	}

	rt, err := f.Start(context.Background(), app.StartRequest{
		SessionID: "s1",
		Agent:     domain.AgentClaude,
		Cwd:       cwd,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = rt.Close()

	titler := &Titler{
		Binary: bin,
		EnvSource: func() []string {
			return []string{"CUSTOM_CLAUDE_VAR=from-titler"}
		},
	}
	if _, err := titler.Title(context.Background(), "hi", "hello"); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.TrimSpace(string(raw))
	for _, want := range []string{"v1", "v2", "from-titler"} {
		if !strings.Contains(got, want) {
			t.Fatalf("env log = %q, missing %q", got, want)
		}
	}
}

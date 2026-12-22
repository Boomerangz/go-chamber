package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestFactoryEnvSourceAndRecycleIdle(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  printf 'codex-cli %s\n' "${CUSTOM_CODEX_VER:-0.1.0}"
  exit 0
fi
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"id":%s,"result":{"userAgent":"codex"}}\n' "$id"
      ;;
    *'"method":"account/read"'*)
      printf '{"id":%s,"result":{"account":{"type":"chatgpt","email":"%s","planType":"pro"}}}\n' "$id" "${CUSTOM_CODEX_EMAIL:-none}"
      ;;
    *'"method":"model/list"'*)
      printf '{"id":%s,"result":{"data":[{"model":"%s","displayName":"Model","isDefault":true}]}}\n' "$id" "${CUSTOM_CODEX_MODEL:-m1}"
      ;;
  esac
done
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	email := "first@example.com"
	model := "gpt-first"
	ver := "1.2.3"
	f := &Factory{
		Binary: bin,
		EnvSource: func() []string {
			return []string{
				"CUSTOM_CODEX_EMAIL=" + email,
				"CUSTOM_CODEX_MODEL=" + model,
				"CUSTOM_CODEX_VER=" + ver,
			}
		},
	}
	t.Cleanup(f.Close)

	if got := f.ClientVersion(context.Background()); got != "1.2.3" {
		t.Fatalf("ClientVersion = %q, want 1.2.3", got)
	}
	acc1, err := f.Account(context.Background(), domain.AgentCodex)
	if err != nil || acc1.Email != "first@example.com" {
		t.Fatalf("Account 1 = %+v, %v", acc1, err)
	}
	models1, err := f.Models(context.Background(), domain.AgentCodex)
	if err != nil || len(models1) != 1 || models1[0].ID != "gpt-first" {
		t.Fatalf("Models 1 = %+v, %v", models1, err)
	}

	// Update dynamic env and recycle idle server + model cache.
	email = "second@example.com"
	model = "gpt-second"
	f.RecycleIdle()

	acc2, err := f.Account(context.Background(), domain.AgentCodex)
	if err != nil || acc2.Email != "second@example.com" {
		t.Fatalf("Account 2 after RecycleIdle = %+v, %v", acc2, err)
	}
	models2, err := f.Models(context.Background(), domain.AgentCodex)
	if err != nil || len(models2) != 1 || models2[0].ID != "gpt-second" {
		t.Fatalf("Models 2 after RecycleIdle = %+v, %v", models2, err)
	}
}

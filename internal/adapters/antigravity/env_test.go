package antigravity

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestFactoryEnvSourceAndInvalidateEnv(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy")
	script := `#!/bin/sh
if [ "$1" = "models" ]; then
  printf '  %s  Custom Model\n' "${CUSTOM_AGY_MODEL:-gemini-4-neon-high}"
  exit 0
fi
if [ "$1" = "usage" ]; then
  printf '{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"%s","buckets":[{"id":"b1","name":"5h","window":"5h","remaining_fraction":0.5}]}]}}}\n' "${CUSTOM_AGY_GROUP:-GroupA}"
  exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	model := "gemini-4-neon-high"
	group := "GroupA"
	f := &Factory{
		Binary: bin,
		EnvSource: func() []string {
			return []string{
				"CUSTOM_AGY_MODEL=" + model,
				"CUSTOM_AGY_GROUP=" + group,
			}
		},
	}

	models1, err := f.Models(context.Background(), domain.AgentAntigravity)
	if err != nil || len(models1) == 0 || models1[0].ID != "gemini-4-neon" {
		t.Fatalf("Models 1 = %+v, %v", models1, err)
	}
	q1, err := f.RateLimits(context.Background(), domain.AgentAntigravity)
	if err != nil || len(q1.Windows) == 0 || q1.Windows[0].Name != "GroupA · 5h" {
		t.Fatalf("RateLimits 1 = %+v, %v", q1, err)
	}

	model = "gemini-4-carbon-high"
	group = "GroupB"
	f.InvalidateEnv()

	models2, err := f.Models(context.Background(), domain.AgentAntigravity)
	if err != nil || len(models2) == 0 || models2[0].ID != "gemini-4-carbon" {
		t.Fatalf("Models 2 after InvalidateEnv = %+v, %v", models2, err)
	}
	q2, err := f.RateLimits(context.Background(), domain.AgentAntigravity)
	if err != nil || len(q2.Windows) == 0 || q2.Windows[0].Name != "GroupB · 5h" {
		t.Fatalf("RateLimits 2 = %+v, %v", q2, err)
	}
}

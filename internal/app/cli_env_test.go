package app_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type memCLIEnvRepo struct {
	mu   sync.Mutex
	data map[domain.AgentKind][]app.CLIEnvStored
}

func newMemCLIEnvRepo() *memCLIEnvRepo {
	return &memCLIEnvRepo{data: map[domain.AgentKind][]app.CLIEnvStored{}}
}

func (r *memCLIEnvRepo) LoadAllCLIEnv(_ context.Context) (map[domain.AgentKind][]app.CLIEnvStored, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[domain.AgentKind][]app.CLIEnvStored, len(r.data))
	for k, v := range r.data {
		out[k] = append([]app.CLIEnvStored(nil), v...)
	}
	return out, nil
}

func (r *memCLIEnvRepo) LoadCLIEnv(_ context.Context, agent domain.AgentKind) ([]app.CLIEnvStored, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]app.CLIEnvStored(nil), r.data[agent]...), nil
}

func (r *memCLIEnvRepo) SaveCLIEnv(_ context.Context, agent domain.AgentKind, entries []app.CLIEnvStored) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data[agent] = append([]app.CLIEnvStored(nil), entries...)
	return nil
}

func strPtr(s string) *string { return &s }

func TestCLIEnvAgentKindIsCLI(t *testing.T) {
	for _, agent := range []domain.AgentKind{domain.AgentClaude, domain.AgentCodex, domain.AgentOpenCode, domain.AgentAntigravity} {
		if !agent.IsCLI() {
			t.Fatalf("expected %q to be a CLI agent", agent)
		}
	}
	for _, agent := range []domain.AgentKind{domain.AgentNative, "", "unknown"} {
		if agent.IsCLI() {
			t.Fatalf("expected %q not to be a CLI agent", agent)
		}
	}
}

func TestCLIEnvSettingsSaveMaskPreserveAndWarm(t *testing.T) {
	ctx := t.Context()
	repo := newMemCLIEnvRepo()
	var changed []domain.AgentKind
	svc := app.NewCLIEnvSettings(repo).WithOnChange(func(a domain.AgentKind) {
		changed = append(changed, a)
	})

	all, err := svc.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []domain.AgentKind{domain.AgentClaude, domain.AgentCodex, domain.AgentOpenCode, domain.AgentAntigravity} {
		if list, ok := all[a]; !ok || len(list) != 0 {
			t.Fatalf("default list for %s = %#v (ok=%v), want empty slice", a, list, ok)
		}
	}

	// Save plain + secret variables for Claude.
	saved, err := svc.Save(ctx, domain.AgentClaude, []app.CLIEnvVarInput{
		{Name: " ANTHROPIC_BASE_URL ", Value: strPtr("https://proxy.example/v1"), Secret: false},
		{Name: "ANTHROPIC_AUTH_TOKEN", Value: strPtr("sk-ant-secret"), Secret: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantView := []app.CLIEnvVarView{
		{Name: "ANTHROPIC_BASE_URL", Value: "https://proxy.example/v1", Secret: false},
		{Name: "ANTHROPIC_AUTH_TOKEN", Secret: true, HasValue: true},
	}
	if !reflect.DeepEqual(saved, wantView) {
		t.Fatalf("saved view = %#v, want %#v", saved, wantView)
	}
	if !reflect.DeepEqual(changed, []domain.AgentKind{domain.AgentClaude}) {
		t.Fatalf("changed callbacks = %v, want [claude]", changed)
	}

	// Subprocess Env returns unmasked KEY=VALUE pairs.
	wantEnv := []string{
		"ANTHROPIC_BASE_URL=https://proxy.example/v1",
		"ANTHROPIC_AUTH_TOKEN=sk-ant-secret",
	}
	if got := svc.Env(domain.AgentClaude); !reflect.DeepEqual(got, wantEnv) {
		t.Fatalf("Env(claude) = %#v, want %#v", got, wantEnv)
	}
	if got := svc.Env(domain.AgentCodex); len(got) != 0 {
		t.Fatalf("Env(codex) = %#v, want empty", got)
	}

	// Saving again without supplying secret value preserves stored secret.
	saved2, err := svc.Save(ctx, domain.AgentClaude, []app.CLIEnvVarInput{
		{Name: "ANTHROPIC_BASE_URL", Value: strPtr("https://proxy2.example/v1"), Secret: false},
		{Name: "ANTHROPIC_AUTH_TOKEN", Value: nil, Secret: true},
		{Name: "NO_PROXY", Value: strPtr("localhost,127.0.0.1"), Secret: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(saved2) != 3 || saved2[1].Value != "" || !saved2[1].Secret || !saved2[1].HasValue {
		t.Fatalf("secret leaked or lost after update: %#v", saved2)
	}
	wantEnv2 := []string{
		"ANTHROPIC_BASE_URL=https://proxy2.example/v1",
		"ANTHROPIC_AUTH_TOKEN=sk-ant-secret",
		"NO_PROXY=localhost,127.0.0.1",
	}
	if got := svc.Env(domain.AgentClaude); !reflect.DeepEqual(got, wantEnv2) {
		t.Fatalf("Env(claude) after preserve = %#v, want %#v", got, wantEnv2)
	}

	// Replacing a secret overwrites it.
	if _, err := svc.Save(ctx, domain.AgentClaude, []app.CLIEnvVarInput{
		{Name: "ANTHROPIC_AUTH_TOKEN", Value: strPtr("sk-ant-rotated"), Secret: true},
	}); err != nil {
		t.Fatal(err)
	}
	if got := svc.Env(domain.AgentClaude); !reflect.DeepEqual(got, []string{"ANTHROPIC_AUTH_TOKEN=sk-ant-rotated"}) {
		t.Fatalf("Env(claude) after rotate = %#v", got)
	}

	// A new service instance loads existing entries via Warm.
	restarted := app.NewCLIEnvSettings(repo)
	if err := restarted.Warm(ctx); err != nil {
		t.Fatal(err)
	}
	if got := restarted.Env(domain.AgentClaude); !reflect.DeepEqual(got, []string{"ANTHROPIC_AUTH_TOKEN=sk-ant-rotated"}) {
		t.Fatalf("restarted Env(claude) = %#v", got)
	}
}

func TestCLIEnvSettingsValidationAndSecretExfiltrationGuard(t *testing.T) {
	ctx := t.Context()
	repo := newMemCLIEnvRepo()
	svc := app.NewCLIEnvSettings(repo)

	if _, err := svc.Save(ctx, domain.AgentClaude, []app.CLIEnvVarInput{
		{Name: "API_TOKEN", Value: strPtr("top-secret"), Secret: true},
	}); err != nil {
		t.Fatal(err)
	}

	// Attempting to uncheck Secret without providing a new plain value must fail.
	if _, err := svc.Save(ctx, domain.AgentClaude, []app.CLIEnvVarInput{
		{Name: "API_TOKEN", Value: nil, Secret: false},
	}); !errors.Is(err, app.ErrInvalidCLIEnv) {
		t.Fatalf("expected ErrInvalidCLIEnv on secret uncheck without value, got %v", err)
	}

	cases := []struct {
		name  string
		agent domain.AgentKind
		vars  []app.CLIEnvVarInput
	}{
		{
			name:  "non-cli agent",
			agent: domain.AgentNative,
			vars:  []app.CLIEnvVarInput{{Name: "FOO", Value: strPtr("bar")}},
		},
		{
			name:  "invalid var name digit prefix",
			agent: domain.AgentCodex,
			vars:  []app.CLIEnvVarInput{{Name: "1FOO", Value: strPtr("bar")}},
		},
		{
			name:  "invalid var name with equals",
			agent: domain.AgentCodex,
			vars:  []app.CLIEnvVarInput{{Name: "FOO=BAR", Value: strPtr("baz")}},
		},
		{
			name:  "duplicate var name",
			agent: domain.AgentAntigravity,
			vars: []app.CLIEnvVarInput{
				{Name: "HTTPS_PROXY", Value: strPtr("http://a")},
				{Name: "HTTPS_PROXY", Value: strPtr("http://b")},
			},
		},
		{
			name:  "new secret without value",
			agent: domain.AgentAntigravity,
			vars:  []app.CLIEnvVarInput{{Name: "NEW_SECRET", Value: nil, Secret: true}},
		},
		{
			name:  "new secret with empty value",
			agent: domain.AgentAntigravity,
			vars:  []app.CLIEnvVarInput{{Name: "NEW_SECRET", Value: strPtr(""), Secret: true}},
		},
		{
			name:  "nul byte in value",
			agent: domain.AgentCodex,
			vars:  []app.CLIEnvVarInput{{Name: "FOO", Value: strPtr("a\x00b")}},
		},
		{
			name:  "oversized value",
			agent: domain.AgentCodex,
			vars:  []app.CLIEnvVarInput{{Name: "FOO", Value: strPtr(strings.Repeat("x", 16385))}},
		},
		{
			name:  "reserved opencode password",
			agent: domain.AgentOpenCode,
			vars:  []app.CLIEnvVarInput{{Name: "OPENCODE_SERVER_PASSWORD", Value: strPtr("bad")}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.Save(ctx, tc.agent, tc.vars); !errors.Is(err, app.ErrInvalidCLIEnv) {
				t.Fatalf("Save(%s) error = %v, want ErrInvalidCLIEnv", tc.name, err)
			}
		})
	}
}

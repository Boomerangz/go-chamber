package sqlite_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/igorzygin/go-chamber/internal/adapters/sqlite"
	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestCLIEnvRepoRoundTripAndOrdering(t *testing.T) {
	ctx := t.Context()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	repo := store.CLIEnv()
	claudeEntries := []app.CLIEnvStored{
		{Name: "ZZZ_FIRST", Value: "1", Secret: false},
		{Name: "AAA_SECOND", Value: "s3cr3t", Secret: true},
	}
	codexEntries := []app.CLIEnvStored{
		{Name: "HTTPS_PROXY", Value: "http://127.0.0.1:8080", Secret: false},
	}

	if err := repo.SaveCLIEnv(ctx, domain.AgentClaude, claudeEntries); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveCLIEnv(ctx, domain.AgentCodex, codexEntries); err != nil {
		t.Fatal(err)
	}

	gotClaude, err := repo.LoadCLIEnv(ctx, domain.AgentClaude)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotClaude, claudeEntries) {
		t.Fatalf("LoadCLIEnv(claude) = %#v, want %#v", gotClaude, claudeEntries)
	}

	all, err := repo.LoadAllCLIEnv(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(all[domain.AgentClaude], claudeEntries) || !reflect.DeepEqual(all[domain.AgentCodex], codexEntries) {
		t.Fatalf("LoadAllCLIEnv() = %#v", all)
	}

	// Clearing one agent leaves others intact.
	if err := repo.SaveCLIEnv(ctx, domain.AgentClaude, nil); err != nil {
		t.Fatal(err)
	}
	gotClaudeAfterClear, err := repo.LoadCLIEnv(ctx, domain.AgentClaude)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotClaudeAfterClear) != 0 {
		t.Fatalf("expected empty claude entries after clear, got %#v", gotClaudeAfterClear)
	}
	gotCodex, err := repo.LoadCLIEnv(ctx, domain.AgentCodex)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotCodex, codexEntries) {
		t.Fatalf("codex entries disturbed: %#v", gotCodex)
	}
}

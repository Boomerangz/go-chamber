package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativePermissionRulesPersistAndFollowLinkedWorktrees(t *testing.T) {
	ctx := t.Context()
	data, root, checkout, other := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	db := filepath.Join(data, "rules.db")
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	link := func(_ context.Context, cwd string) (string, error) {
		if cwd == checkout {
			return root, nil
		}
		return cwd, nil
	}
	settings := func(store *Store) *nativecore.NativePermissionRules {
		return nativecore.NewNativePermissionRules(store.NativePermissionRules(), store.Sessions(), link, filepath.EvalSymlinks)
	}
	for id, dir := range map[domain.SessionID]string{"main": root, "worktree": checkout, "other": other} {
		s, err := domain.NewSession(id, domain.AgentNative, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Sessions().Save(ctx, s.Snapshot()); err != nil {
			t.Fatal(err)
		}
	}
	permissions := settings(store)
	rule := domain.NativePermissionRule{Scope: "personal", Tool: "read", Resource: "*", Effect: domain.NativePermissionAllow}
	if err := permissions.Save(ctx, "", rule); err != nil {
		t.Fatal(err)
	}
	rule.Scope, rule.Resource, rule.Effect = "project", "secrets/*.txt", domain.NativePermissionDeny
	if err := permissions.Save(ctx, "main", rule); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(checkout, "secrets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "secrets", "key.txt"), []byte("fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("secrets", filepath.Join(checkout, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	permissions = settings(store)
	call := domain.ModelToolCall{Name: "read", Arguments: json.RawMessage(`{"path":"alias/key.txt","offset":5}`)}
	// Fork startup binds the working directory before its new session is saved.
	project := permissions.Bind(ctx, app.StartRequest{SessionID: "unsaved-fork", Cwd: checkout, WorktreeRepo: root, Fork: true})
	if got, err := project(ctx, call); err != nil || got != domain.NativePermissionDeny {
		t.Fatalf("worktree alias effect = %q, %v", got, err)
	}
	external := permissions.Bind(ctx, app.StartRequest{SessionID: "other", Cwd: other})
	if got, err := external(ctx, call); err != nil || got != domain.NativePermissionAllow {
		t.Fatalf("unrelated project effect = %q, %v", got, err)
	}
	list, err := permissions.List(ctx, "worktree")
	if err != nil || len(list.Rules) != 2 || list.Rules[1].Scope != "project" {
		t.Fatalf("rules = %+v, %v", list, err)
	}
	if err := permissions.Delete(ctx, "other", "project", list.Rules[1].ID); !errors.Is(err, nativecore.ErrNativePermissionRuleMissing) {
		t.Fatalf("unrelated project removed rule: %v", err)
	}
	if err := permissions.Delete(ctx, "worktree", "project", list.Rules[1].ID); err != nil {
		t.Fatal(err)
	}
	if got, err := project(ctx, call); err != nil || got != domain.NativePermissionAllow {
		t.Fatalf("open runtime did not see removal: %q, %v", got, err)
	}
}

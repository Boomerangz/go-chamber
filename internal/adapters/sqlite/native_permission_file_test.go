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

func TestNativePermissionFileAppliesReviewedVersionAndSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	root, checkout := t.TempDir(), t.TempDir()
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(checkout, "pkg")
	if err := os.Mkdir(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "portable-permissions.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for id, dir := range map[domain.SessionID]string{"project": root, "linked": checkout} {
		session, err := domain.NewSession(id, domain.AgentNative, dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Sessions().Save(ctx, session.Snapshot()); err != nil {
			t.Fatal(err)
		}
	}
	file := nativecore.NativePermissionFile{
		Source: "opencode.jsonc", Version: "1",
		Rules: []domain.NativePermissionRule{{Tool: "write", Resource: "pkg/result.txt", Effect: "deny"}},
	}
	settings := func(store *Store) *nativecore.NativePermissionRules {
		rootFor := func(_ context.Context, _ string) (string, error) { return root, nil }
		read := func(_ context.Context, dir string) (nativecore.NativePermissionFile, error) {
			if dir != canonicalRoot {
				t.Fatalf("repository file was read from %q, want %q", dir, canonicalRoot)
			}
			return file, nil
		}
		return nativecore.NewNativePermissionRules(store.NativePermissionRules(), store.Sessions(), rootFor, filepath.EvalSymlinks).
			WithProjectFile(read, func(context.Context, string) (string, error) { return checkout, nil })
	}
	rules := settings(store)
	preview, err := rules.PreviewProjectFile(ctx, "linked")
	if err != nil || preview.Version != "1" {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	call := domain.ModelToolCall{Name: "write", Arguments: json.RawMessage(`{"path":"result.txt","content":"fixture"}`)}
	check := func(rules *nativecore.NativePermissionRules, want domain.NativePermissionEffect) {
		bound := rules.Bind(ctx, app.StartRequest{Cwd: pkg, WorktreeRepo: root})
		if effect, err := bound(ctx, call); err != nil || effect != want {
			t.Fatalf("effect = %q, %v; want %q", effect, err, want)
		}
	}
	check(rules, "")
	file.Version = "2"
	if err := rules.ApplyProjectFile(ctx, "linked", preview.Version); !errors.Is(err, nativecore.ErrNativePermissionFileChanged) {
		t.Fatalf("stale apply = %v", err)
	}
	check(rules, "")
	if err := rules.ApplyProjectFile(ctx, "linked", file.Version); err != nil {
		t.Fatal(err)
	}
	file.Version, file.Rules[0].Effect = "3", "allow"
	check(rules, "deny")
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	rules = settings(store)
	check(rules, "deny")
	list, err := rules.List(ctx, "project")
	if err != nil || list.AppliedFile == nil || list.AppliedFile.Version != "2" {
		t.Fatalf("applied file = %+v, %v", list.AppliedFile, err)
	}
	if err := rules.Save(ctx, "project", domain.NativePermissionRule{Scope: "project", Tool: "write", Resource: "result.txt", Effect: "ask"}); err != nil {
		t.Fatal(err)
	}
	check(rules, "ask")
	if err := rules.ClearProjectFile(ctx, "linked"); err != nil {
		t.Fatal(err)
	}
	check(rules, "ask")
	list, err = rules.List(ctx, "project")
	if err != nil || list.AppliedFile != nil {
		t.Fatalf("cleared repository file = %+v, %v", list.AppliedFile, err)
	}
}

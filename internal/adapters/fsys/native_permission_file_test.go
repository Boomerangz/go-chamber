package fsys

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestReadNativePermissionFileTranslatesOpenCodeJSONC(t *testing.T) {
	dir := t.TempDir()
	data := `{
	  // The permission entries stay ordered.
	  "permissions": [
	    { "action": "edit", "resource":"reports/*", "effect":"deny", },
	    { "action": "shell", "resource":"git status", "effect":"allow" },
	    { "action": "shell", "resource":"git diff *", "effect":"allow" },
	    { "action": "shell", "resource":"*", "effect":"allow" },
	    { "action": "shell", "resource":"printf 'http://example.test/*'", "effect":"deny" },
	    { "action": "external_directory", "resource":"*", "effect":"deny" },
	  ],
	}`
	if err := os.WriteFile(filepath.Join(dir, "opencode.jsonc"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadNativePermissionFile(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.NativePermissionRule{
		{Tool: "edit", Resource: "reports/*", Effect: "deny"},
		{Tool: "write", Resource: "reports/*", Effect: "deny"},
		{Tool: "bash", Resource: "git status", Literal: true, Effect: "allow"},
		{Tool: "bash", Resource: "git diff *", Literal: false, Effect: "allow"},
		{Tool: "bash", Resource: "printf 'http://example.test/*'", Effect: "deny"},
	}
	if got.Source != "opencode.jsonc" || got.Version == "" || !reflect.DeepEqual(got.Rules, want) || len(got.Warnings) != 2 {
		t.Fatalf("preview = %+v, want rules %+v and two warnings", got, want)
	}
}

func TestReadNativePermissionFilePreservesLegacyOrderAndPrefersNativeFile(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(`{"permission":{"*":"ask","read":{"*":"allow","private/*":"deny","private/example":"allow"},"bash":"deny"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadNativePermissionFile(ctx, dir)
	if err != nil || len(got.Rules) != 5 || got.Rules[2].Resource != "private/*" || got.Rules[3].Resource != "private/example" {
		t.Fatalf("ordered legacy rules = %+v, %v", got, err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".agents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".agents", "native-permissions.json"), []byte(`{"rules":[{"tool":"read","resource":"settings.json","literal":true,"effect":"ask"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = ReadNativePermissionFile(ctx, dir)
	if err != nil || got.Source != ".agents/native-permissions.json" || len(got.Rules) != 1 || !got.Rules[0].Literal {
		t.Fatalf("native rules = %+v, %v", got, err)
	}
}

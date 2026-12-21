package sqlite

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNativeSettingsReposCRUDAndEraseSession(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = store.Close() }()

	// 1. Compaction repo
	comp := store.NativeCompaction()
	if got, err := comp.LoadNativeCompaction(ctx, ""); err != nil || got != nil {
		t.Fatalf("initial compaction = (%+v, %v)", got, err)
	}
	pct := 80
	off := false
	if err := comp.SaveNativeCompaction(ctx, "", domain.NativeCompactionOverride{ThresholdPercent: &pct, ClearToolOutputs: &off}); err != nil {
		t.Fatalf("SaveNativeCompaction: %v", err)
	}
	gotComp, err := comp.LoadNativeCompaction(ctx, "")
	if err != nil || gotComp == nil || *gotComp.ThresholdPercent != 80 || *gotComp.ClearToolOutputs != false {
		t.Fatalf("LoadNativeCompaction = (%+v, %v)", gotComp, err)
	}
	if err := comp.DeleteNativeCompaction(ctx, ""); err != nil {
		t.Fatalf("DeleteNativeCompaction: %v", err)
	}

	// 2. Standalone Hooks repo
	hooksRepo := store.NativeHooks()
	hook := domain.NativeHook{
		ID: "lint", Name: "Lint", Event: domain.HookToolBefore, Command: "/bin/true",
		Args: []string{"--check"}, TimeoutSeconds: 15, Tools: []string{"bash", "edit"}, Enabled: true,
	}
	if err := hooksRepo.SaveNativeHook(ctx, "/repo", hook); err != nil {
		t.Fatalf("SaveNativeHook: %v", err)
	}
	listed, err := hooksRepo.ListNativeHooks(ctx, "/repo")
	if err != nil || len(listed) != 1 || listed[0].ID != "lint" || len(listed[0].Tools) != 2 {
		t.Fatalf("ListNativeHooks = (%+v, %v)", listed, err)
	}
	if err := hooksRepo.DeleteNativeHook(ctx, "/repo", "lint"); err != nil {
		t.Fatalf("DeleteNativeHook: %v", err)
	}
	if listed, err := hooksRepo.ListNativeHooks(ctx, "/repo"); err != nil || len(listed) != 0 {
		t.Fatalf("after delete ListNativeHooks = (%+v, %v)", listed, err)
	}

	// 3. Project skill prefs
	scopedPrefs, ok := store.NativeSkillPrefs().(extensions.ScopedSkillPrefRepo)
	if !ok {
		t.Fatal("NativeSkillPrefs does not implement ScopedSkillPrefRepo")
	}
	yes := true
	if err := scopedPrefs.SetProjectSkillPref(ctx, "/repo", "deploy", &yes); err != nil {
		t.Fatalf("SetProjectSkillPref: %v", err)
	}
	prefs, err := scopedPrefs.ProjectSkillPrefs(ctx, "/repo")
	if err != nil || !prefs["deploy"] {
		t.Fatalf("ProjectSkillPrefs = (%+v, %v)", prefs, err)
	}
	if err := scopedPrefs.SetProjectSkillPref(ctx, "/repo", "deploy", nil); err != nil {
		t.Fatalf("clear SetProjectSkillPref: %v", err)
	}
	if prefs, err := scopedPrefs.ProjectSkillPrefs(ctx, "/repo"); err != nil || len(prefs) != 0 {
		t.Fatalf("after clear ProjectSkillPrefs = (%+v, %v)", prefs, err)
	}

	// 4. Session overrides & EraseSession cleanup
	ovRepo := store.NativeSessionOverrides()
	if err := ovRepo.SaveNativeSessionOverrides(ctx, "sess-1", domain.NativeSessionOverrides{
		Skills: map[string]bool{"deploy": false},
		MCP:    map[string]bool{"github": true},
	}); err != nil {
		t.Fatalf("SaveNativeSessionOverrides: %v", err)
	}
	gotOv, err := ovRepo.LoadNativeSessionOverrides(ctx, "sess-1")
	if err != nil || gotOv.Skills["deploy"] != false || !gotOv.MCP["github"] {
		t.Fatalf("LoadNativeSessionOverrides = (%+v, %v)", gotOv, err)
	}
	if err := store.EraseSession(ctx, "sess-1"); err != nil {
		t.Fatalf("EraseSession: %v", err)
	}
	if afterOv, err := ovRepo.LoadNativeSessionOverrides(ctx, "sess-1"); err != nil || !afterOv.IsEmpty() {
		t.Fatalf("after EraseSession overrides = (%+v, %v)", afterOv, err)
	}
}

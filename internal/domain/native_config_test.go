package domain

import (
	"errors"
	"testing"
)

func TestNativeCompactionConfigValidateAndApply(t *testing.T) {
	def := DefaultNativeCompactionConfig()
	if !def.Enabled || def.ThresholdPercent != 60 || !def.ClearToolOutputs {
		t.Fatalf("unexpected default compaction config: %+v", def)
	}
	if err := def.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}

	off := false
	pct := 80
	ov := NativeCompactionOverride{Enabled: &off, ThresholdPercent: &pct}
	if ov.IsEmpty() {
		t.Fatal("override should not be empty")
	}
	applied := def.Apply(&ov)
	if applied.Enabled || applied.ThresholdPercent != 80 || !applied.ClearToolOutputs {
		t.Fatalf("Apply = %+v", applied)
	}

	if err := (NativeCompactionConfig{Enabled: true, ThresholdPercent: 49}).Validate(); !errors.Is(err, ErrInvalidNativeCompaction) {
		t.Fatalf("expected ErrInvalidNativeCompaction for 49, got %v", err)
	}
	if err := (NativeCompactionConfig{Enabled: true, ThresholdPercent: 96}).Validate(); !errors.Is(err, ErrInvalidNativeCompaction) {
		t.Fatalf("expected ErrInvalidNativeCompaction for 96, got %v", err)
	}
	badPct := 10
	if err := (NativeCompactionOverride{ThresholdPercent: &badPct}).Validate(); !errors.Is(err, ErrInvalidNativeCompaction) {
		t.Fatalf("expected ErrInvalidNativeCompaction for override 10, got %v", err)
	}
	if !(NativeCompactionOverride{}).IsEmpty() {
		t.Fatal("zero override must be empty")
	}
}

func TestNativeHookValidateAndToolMatching(t *testing.T) {
	hook := NativeHook{
		ID:             "lint-guard",
		Name:           "Lint Guard",
		Event:          HookToolBefore,
		Command:        "/usr/bin/env",
		Args:           []string{"true"},
		TimeoutSeconds: 15,
		Tools:          []string{"bash", "mcp_*"},
		Enabled:        true,
	}
	if err := hook.Validate(); err != nil {
		t.Fatalf("valid hook failed: %v", err)
	}
	ph := hook.ToPresetHook()
	if !ph.IsEnabled() {
		t.Fatal("expected enabled preset hook")
	}
	if !ph.MatchesTool("bash") || !ph.MatchesTool("mcp_github_list") || ph.MatchesTool("read") {
		t.Fatal("MatchesTool glob mismatch")
	}
	emptyTools := PresetHook{Event: HookToolBefore, Command: "/bin/true"}
	if !emptyTools.MatchesTool("anything") || !emptyTools.IsEnabled() {
		t.Fatal("empty tools/enabled should match all and be enabled")
	}

	disabled := false
	disabledHook := PresetHook{Event: HookTurnBefore, Command: "/bin/true", Enabled: &disabled}
	if disabledHook.IsEnabled() {
		t.Fatal("expected disabled preset hook")
	}

	cases := []struct {
		name string
		mut  func(*NativeHook)
	}{
		{"bad id", func(h *NativeHook) { h.ID = "Bad ID!" }},
		{"bad event", func(h *NativeHook) { h.Event = "nope" }},
		{"empty command", func(h *NativeHook) { h.Command = "" }},
		{"bad glob", func(h *NativeHook) { h.Tools = []string{"[unclosed"} }},
		{"empty tool pattern", func(h *NativeHook) { h.Tools = []string{""} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			copyHook := hook
			tc.mut(&copyHook)
			if err := copyHook.Validate(); !errors.Is(err, ErrInvalidNativeHook) {
				t.Fatalf("expected ErrInvalidNativeHook, got %v", err)
			}
		})
	}
}

func TestNativeSessionOverridesValidateCloneAndKey(t *testing.T) {
	if !(NativeSessionOverrides{}).IsEmpty() {
		t.Fatal("zero overrides should be empty")
	}
	pct := 75
	ov := NativeSessionOverrides{
		Compaction: &NativeCompactionOverride{ThresholdPercent: &pct},
		Skills:     map[string]bool{"my-skill": false},
		MCP:        map[string]bool{"github": true},
		Hooks:      map[string]bool{"hook:lint-guard": false, "preset:reviewer:0": true},
	}
	if ov.IsEmpty() {
		t.Fatal("expected non-empty overrides")
	}
	if err := ov.Validate(); err != nil {
		t.Fatalf("valid overrides failed: %v", err)
	}
	cloned := ov.Clone()
	cloned.Skills["my-skill"] = true
	if ov.Skills["my-skill"] != false {
		t.Fatal("Clone shared skills map")
	}

	bad := NativeSessionOverrides{Skills: map[string]bool{"": false}}
	if err := bad.Validate(); !errors.Is(err, ErrInvalidNativeSessionOverrides) {
		t.Fatalf("expected ErrInvalidNativeSessionOverrides, got %v", err)
	}

	if got := StandaloneHookKey("lint-guard"); got != "hook:lint-guard" {
		t.Fatalf("StandaloneHookKey = %q", got)
	}
	if got := PresetHookKey("custom", PresetHook{ID: "my-hook"}, 0); got != "preset:custom:my-hook" {
		t.Fatalf("PresetHookKey with ID = %q", got)
	}
	if got := PresetHookKey("custom", PresetHook{}, 2); got != "preset:custom:2" {
		t.Fatalf("PresetHookKey by index = %q", got)
	}
}

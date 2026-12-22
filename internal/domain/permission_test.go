package domain

import (
	"errors"
	"testing"
)

func TestPermissionModeIsCheckedPerAgent(t *testing.T) {
	claude, _ := NewSession("c", AgentClaude, "/w")
	codex, _ := NewSession("x", AgentCodex, "/w")
	agy, _ := NewSession("a", AgentAntigravity, "/w")
	for _, tc := range []struct {
		s    *Session
		mode string
		ok   bool
	}{
		{claude, "plan", true},
		{claude, "acceptEdits", true},
		{claude, "bypassPermissions", true},
		{claude, "default", true},
		{claude, "", true},
		{claude, "full-access", false},
		{codex, "read-only", true},
		{codex, "auto", true},
		{codex, "full-access", true},
		{codex, "plan", false},
		{agy, "plan", true},
		{agy, "default", true},
		{agy, "accept-edits", true},
		{agy, "auto", true},
		{agy, "", true},
		{agy, "full-access", false},
		{agy, "bypassPermissions", false},
	} {
		err := tc.s.SetPermissionMode(tc.mode)
		if tc.ok != (err == nil) {
			t.Errorf("%s SetPermissionMode(%q) = %v", tc.s.Agent(), tc.mode, err)
		}
		if !tc.ok && !errors.Is(err, ErrInvalidPermissionMode) {
			t.Errorf("err = %v, want ErrInvalidPermissionMode", err)
		}
	}
	if got := codex.PermissionMode(); got != "full-access" {
		t.Fatalf("an invalid mode changed the mode to %q", got)
	}
}

func TestPermissionModeSurvivesRestoreAndFork(t *testing.T) {
	s, _ := NewSession("s", AgentClaude, "/w")
	_ = s.SetPermissionMode("plan")
	snap := s.Snapshot()
	if snap.PermissionMode != "plan" {
		t.Fatalf("snapshot mode = %q", snap.PermissionMode)
	}
	r, _ := RestoreSession(snap)
	if r.PermissionMode() != "plan" {
		t.Fatalf("restored mode = %q", r.PermissionMode())
	}
	_ = r.RuntimeAttached("native")
	f, err := NewForkSession("f", r)
	if err != nil {
		t.Fatal(err)
	}
	if f.PermissionMode() != "plan" {
		t.Fatalf("fork mode = %q", f.PermissionMode())
	}
}

func TestAcceptsPermissionModeMatchesTheSession(t *testing.T) {
	for _, tc := range []struct {
		agent AgentKind
		mode  string
		ok    bool
	}{
		{AgentClaude, "plan", true},
		{AgentClaude, "", true},
		{AgentCodex, "plan", false},
		{AgentOpenCode, "plan", false},
		{AgentOpenCode, "", true},
	} {
		if got := AcceptsPermissionMode(tc.agent, tc.mode); got != tc.ok {
			t.Errorf("AcceptsPermissionMode(%s, %q) = %v", tc.agent, tc.mode, got)
		}
	}
}

func TestOnlyModesWithoutAnyCheckAreUnbounded(t *testing.T) {
	for mode, want := range map[string]bool{
		"bypassPermissions": true, "full-access": true,
		"": false, "default": false, "plan": false, "acceptEdits": false, "read-only": false, "auto": false,
	} {
		if got := UnboundedPermissionMode(mode); got != want {
			t.Errorf("UnboundedPermissionMode(%q) = %v", mode, got)
		}
	}
}

func TestDelegateChildPermissionMode(t *testing.T) {
	cases := []struct {
		name      string
		parent    string
		target    AgentKind
		requested string
		want      string
		wantAppr  bool
		wantErr   bool
	}{
		{"native inherit", "auto", AgentNative, "", "auto", false, false},
		{"native narrow", "full-access", AgentNative, "read-only", "read-only", false, false},
		{"native safety-net narrow to auto", "safety-net", AgentNative, "auto", "auto", false, false},
		{"native auto cannot widen to safety-net", "auto", AgentNative, "safety-net", "", false, true},
		{"native safety-net cannot widen to full-access", "safety-net", AgentNative, "full-access", "", false, true},
		{"native full-access narrow to safety-net", "full-access", AgentNative, "safety-net", "safety-net", false, false},
		{"native widen rejected", "read-only", AgentNative, "auto", "", false, true},
		{"claude read-only -> plan", "auto", AgentClaude, "read-only", "plan", false, false},
		{"claude auto -> default", "auto", AgentClaude, "", "default", false, false},
		{"claude safety-net -> acceptEdits", "safety-net", AgentClaude, "", "acceptEdits", false, false},
		{"claude full -> bypassPermissions", "full-access", AgentClaude, "full-access", "bypassPermissions", false, false},
		{"codex read-only", "auto", AgentCodex, "read-only", "read-only", false, false},
		{"codex safety-net -> auto no approval", "safety-net", AgentCodex, "", "auto", false, false},
		{"codex auto under auto needs approval", "auto", AgentCodex, "", "auto", true, false},
		{"codex auto under empty parent needs approval", "", AgentCodex, "auto", "auto", true, false},
		{"codex auto under full-access no approval", "full-access", AgentCodex, "auto", "auto", false, false},
		{"codex full-access", "full-access", AgentCodex, "full-access", "full-access", false, false},
		{"antigravity read-only -> plan", "auto", AgentAntigravity, "read-only", "plan", false, false},
		{"antigravity auto -> default", "auto", AgentAntigravity, "", "default", false, false},
		{"antigravity safety-net -> accept-edits", "safety-net", AgentAntigravity, "", "accept-edits", false, false},
		{"antigravity full-access -> auto", "full-access", AgentAntigravity, "full-access", "auto", false, false},
		{"opencode under full-access", "full-access", AgentOpenCode, "", "", false, false},
		{"opencode under auto rejected", "auto", AgentOpenCode, "", "", false, true},
		{"opencode under read-only rejected", "read-only", AgentOpenCode, "read-only", "", false, true},
		{"opencode narrowed under full-access rejected", "full-access", AgentOpenCode, "read-only", "", false, true},
		{"unknown target agent", "auto", AgentKind("other"), "", "", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DelegateChildPermissionMode(tc.parent, tc.target, tc.requested)
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidPermissionMode) {
					t.Fatalf("got (%q, %v), want ErrInvalidPermissionMode", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got != tc.want {
				t.Fatalf("mode = %q, want %q", got, tc.want)
			}
			if appr := DelegateChildNeedsApproval(tc.parent, tc.target, got); appr != tc.wantAppr {
				t.Fatalf("needsApproval = %v, want %v", appr, tc.wantAppr)
			}
		})
	}
}

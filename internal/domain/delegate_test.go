package domain

import (
	"errors"
	"testing"
)

func TestDelegateMayDrive(t *testing.T) {
	const home = "/Users/me"
	cases := []struct {
		agent AgentKind
		mode  string
		cwd   string
		ok    bool
	}{
		{AgentClaude, "", "/Users/me/project", true},
		{AgentClaude, "default", "/Users/me/project", true},
		{AgentClaude, "plan", "/Users/me", true},
		{AgentClaude, "acceptEdits", "/Users/me/project", true},
		{AgentCodex, "read-only", "/", true},
		{AgentCodex, "auto", "/Users/me/project", true},
		{AgentAntigravity, "", "/Users/me/project", true},
		{AgentAntigravity, "", "/Users/me", false},
		{AgentAntigravity, "", "/Users", false},
		{AgentAntigravity, "default", "/Users/me", true},
		{AgentAntigravity, "plan", "/", true},
		{AgentAntigravity, "accept-edits", "/Users/me/project", true},
		{AgentAntigravity, "auto", "/Users/me/project", true},
		// Unchecked modes.
		{AgentClaude, "bypassPermissions", "/Users/me/project", false},
		{AgentCodex, "full-access", "/Users/me/project", false},
		// go-chamber sets no mode for OpenCode; its default allows shell and edits.
		{AgentOpenCode, "", "/Users/me/project", false},
		// Edits taken unasked reach the shell's own startup files.
		{AgentClaude, "acceptEdits", "/Users/me", false},
		{AgentClaude, "acceptEdits", "/Users/me/", false},
		{AgentClaude, "acceptEdits", "/Users", false},
		{AgentAntigravity, "accept-edits", "/Users/me", false},
		{AgentAntigravity, "auto", "/Users", false},
		{AgentCodex, "auto", "/", false},
		{AgentCodex, "auto", "/Users/me/../me", false},
		{AgentCodex, "auto", "/Users/meme", true},
	}
	for _, c := range cases {
		err := DelegateMayDrive(c.agent, c.mode, c.cwd, home)
		if (err == nil) != c.ok {
			t.Errorf("%s %q in %s: err = %v, want ok=%v", c.agent, c.mode, c.cwd, err, c.ok)
		}
		if err != nil && !errors.Is(err, ErrDelegateUnchecked) {
			t.Errorf("%s %q in %s: err = %v, want ErrDelegateUnchecked", c.agent, c.mode, c.cwd, err)
		}
	}
}

func TestDelegateMayDriveWithoutAHome(t *testing.T) {
	if err := DelegateMayDrive(AgentClaude, "acceptEdits", "/srv", ""); err != nil {
		t.Fatalf("err = %v", err)
	}
}

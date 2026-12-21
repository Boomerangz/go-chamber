package hooks

import (
	"context"
	"testing"

	"github.com/igorzygin/go-chamber/internal/app/extensions"
	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestHookToolGlobFilterAndTestRunner(t *testing.T) {
	ctx := context.Background()
	h := New(domain.PresetHook{
		Name:    "deny-bash-only",
		Event:   domain.HookToolBefore,
		Command: "/bin/sh",
		Args:    []string{"-c", `printf '{"decision":"deny","reason":"blocked"}'`},
		Tools:   []string{"bash", "mcp_*"},
	})

	// Non-matching tool skips execution cleanly.
	dec, err := h.ToolBefore(ctx, &extensions.ToolBeforeEvent{
		Call: domain.ModelToolCall{ID: "1", Name: "read"},
	})
	if err != nil || dec.Deny {
		t.Fatalf("read should not match filter: dec=%+v err=%v", dec, err)
	}

	// Matching glob denies.
	dec, err = h.ToolBefore(ctx, &extensions.ToolBeforeEvent{
		Call: domain.ModelToolCall{ID: "2", Name: "mcp_github_issue"},
	})
	if err != nil || !dec.Deny || dec.Reason != "blocked" {
		t.Fatalf("mcp_github_issue should match filter: dec=%+v err=%v", dec, err)
	}

	// Test() runner reports parsed decision and skip status.
	res := Test(ctx, domain.PresetHook{
		Name:    "deny-bash",
		Event:   domain.HookToolBefore,
		Command: "/bin/sh",
		Args:    []string{"-c", `printf '{"decision":"deny","reason":"no bash"}'`},
		Tools:   []string{"bash"},
	}, t.TempDir(), "bash")
	if !res.OK || res.Decision != "deny" || res.Reason != "no bash" || res.ExitCode != 0 {
		t.Fatalf("Test(bash) = %+v", res)
	}
	skipped := Test(ctx, domain.PresetHook{
		Name:    "deny-bash",
		Event:   domain.HookToolBefore,
		Command: "/bin/sh",
		Args:    []string{"-c", `exit 1`},
		Tools:   []string{"bash"},
	}, t.TempDir(), "read")
	if !skipped.OK || !skipped.Skipped {
		t.Fatalf("Test(read) should be skipped, got %+v", skipped)
	}
}

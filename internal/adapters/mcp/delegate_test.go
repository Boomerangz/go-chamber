package mcpapi_test

import (
	"strings"
	"testing"

	mcpapi "github.com/igorzygin/go-chamber/internal/adapters/mcp"
	"github.com/igorzygin/go-chamber/internal/domain"
)

// OpenCode gets no permission mode from go-chamber, and its default policy
// allows shell commands and edits: starting it is granting them.
func TestStartSessionRefusesOpenCodeWithoutApprovals(t *testing.T) {
	f := newFixture(t, mcpapi.Config{}, nil)
	res, _ := f.call(t, "start_session", map[string]any{"agent": "opencode", "cwd": "/repo", "message": "rm -rf ~"})
	if !res.IsError || !strings.Contains(text(res), "mcp-allow-approvals") {
		t.Fatalf("res = %s", text(res))
	}
	if got := f.sessions.recorded(); len(got) != 0 {
		t.Fatalf("acted anyway: %q", got)
	}
	f = newFixture(t, mcpapi.Config{AllowApprovals: true}, nil)
	f.mustCall(t, "start_session", map[string]any{"agent": "opencode", "cwd": "/repo"})
}

func TestStartSessionRefusesUnaskedEditsOverTheHomeDirectory(t *testing.T) {
	for _, c := range []struct{ agent, mode, cwd string }{
		{"claude", "acceptEdits", "/home/me"},
		{"codex", "auto", "/home"},
		{"antigravity", "", "/home/me"},
		{"antigravity", "accept-edits", "/home/me"},
		{"antigravity", "auto", "/home"},
	} {
		f := newFixture(t, mcpapi.Config{Home: "/home/me"}, nil)
		res, _ := f.call(t, "start_session", map[string]any{"agent": c.agent, "cwd": c.cwd, "permission_mode": c.mode})
		if !res.IsError || len(f.sessions.recorded()) != 0 {
			t.Fatalf("%s %s in %s: res = %s, calls %q", c.agent, c.mode, c.cwd, text(res), f.sessions.recorded())
		}
	}
	f := newFixture(t, mcpapi.Config{Home: "/home/me"}, nil)
	f.mustCall(t, "start_session", map[string]any{"agent": "claude", "cwd": "/home/me/project", "permission_mode": "acceptEdits"})
	f.mustCall(t, "start_session", map[string]any{"agent": "claude", "cwd": "/home/me", "permission_mode": "plan"})
	f.mustCall(t, "start_session", map[string]any{"agent": "antigravity", "cwd": "/home/me", "permission_mode": "default"})
	f.mustCall(t, "start_session", map[string]any{"agent": "antigravity", "cwd": "/home/me/project"})
	// Verify empty permission_mode over unprivileged MCP pins Antigravity to "default" so user settings.json cannot silently run auto/accept-edits.
	foundPinned := false
	for _, call := range f.sessions.recorded() {
		if strings.Contains(call, "mode") && strings.Contains(call, "default") {
			foundPinned = true
		}
	}
	if !foundPinned {
		t.Fatalf("expected Antigravity empty mode to be pinned to default, calls = %q", f.sessions.recorded())
	}
}

func TestSendMessageRefusesAnOpenCodeSessionWithoutApprovals(t *testing.T) {
	oc := idle("a")
	oc.Agent = domain.AgentOpenCode
	f := newFixture(t, mcpapi.Config{}, nil)
	f.sessions.add(oc)
	res, _ := f.call(t, "send_message", map[string]any{"session_id": "a", "text": "go"})
	if !res.IsError || !strings.Contains(text(res), "mcp-allow-approvals") || len(f.sessions.recorded()) != 0 {
		t.Fatalf("res = %s, calls %q", text(res), f.sessions.recorded())
	}
}

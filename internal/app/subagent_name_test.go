package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/igorzygin/go-chamber/internal/domain"
)

func TestNewSubagentNameFormatAndCollisionFallback(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		name := NewSubagentName(func(c string) bool { return seen[c] })
		if !domain.IsWordSubagentName(name) {
			t.Fatalf("NewSubagentName() = %q, want valid word name", name)
		}
		if seen[name] {
			t.Fatalf("duplicate name %q", name)
		}
		seen[name] = true
	}

	// Reject every two-word name so generator falls back to a three-word name.
	triple := NewSubagentName(func(c string) bool {
		return strings.Count(c, "-") < 2
	})
	if !domain.IsWordSubagentName(triple) || strings.Count(triple, "-") != 2 {
		t.Fatalf("triple fallback = %q, want 3-word name", triple)
	}

	// Even when taken always reports true, generator terminates with a valid word name.
	forced := NewSubagentName(func(string) bool { return true })
	if !domain.IsWordSubagentName(forced) {
		t.Fatalf("forced fallback = %q, want valid word name", forced)
	}
}

func TestStartNativeChildAssignsWordBasedSessionID(t *testing.T) {
	ctx := context.Background()
	cwd := t.TempDir()
	nativeRT := newFakeRuntime("amber-falcon")
	claudeRT := newFakeRuntime("claude-native-1")
	repo, bus, factory := newMemRepo(), newFakeBus(), &fakeFactory{runtimes: []*fakeRuntime{nativeRT, claudeRT}}

	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Runtimes: factory,
		Bus:      bus,
		Eraser:   repo,
		Now:      func() time.Time { return archiveClock },
	})
	t.Cleanup(mgr.Close)

	root, err := mgr.CreateSession(ctx, domain.AgentNative, cwd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetPermissionMode(ctx, root.ID, "auto"); err != nil {
		t.Fatal(err)
	}

	// Native child with word-based ThreadID reuses that word name as SessionID.
	nativeChild, err := mgr.StartNativeChild(ctx, root.ID, NativeChildRequest{
		Agent:          domain.AgentNative,
		ThreadID:       "amber-falcon",
		Title:          "Inspect",
		PermissionMode: "read-only",
	}, nil)
	if err != nil {
		t.Fatalf("StartNativeChild native: %v", err)
	}
	if nativeChild.ID != "amber-falcon" {
		t.Fatalf("native child SessionID = %q, want amber-falcon", nativeChild.ID)
	}

	// If a second child asks for the already-taken preferred word name, it gets a fresh word name.
	otherRT := newFakeRuntime("amber-falcon")
	factory.runtimes = append(factory.runtimes, otherRT)
	secondNative, err := mgr.StartNativeChild(ctx, root.ID, NativeChildRequest{
		Agent:          domain.AgentNative,
		ThreadID:       "amber-falcon",
		Title:          "Second",
		PermissionMode: "read-only",
	}, nil)
	if err != nil {
		t.Fatalf("StartNativeChild duplicate preferred: %v", err)
	}
	if !domain.IsWordSubagentName(string(secondNative.ID)) || secondNative.ID == "amber-falcon" {
		t.Fatalf("duplicate preferred SessionID = %q, want distinct word name", secondNative.ID)
	}

	// External CLI child without ThreadID gets a generated word-based SessionID.
	claudeChild, err := mgr.StartNativeChild(ctx, root.ID, NativeChildRequest{
		Agent:          domain.AgentClaude,
		Task:           "review code",
		Title:          "Review",
		PermissionMode: "read-only",
	}, nil)
	if err != nil {
		t.Fatalf("StartNativeChild claude: %v", err)
	}
	if !domain.IsWordSubagentName(string(claudeChild.ID)) {
		t.Fatalf("external child SessionID = %q, want word-based name", claudeChild.ID)
	}
	if claudeChild.ID == nativeChild.ID {
		t.Fatalf("external child collided with native child ID %q", claudeChild.ID)
	}
}

func TestSpawnSubagentAssignsWordBasedSessionID(t *testing.T) {
	m, repo, _, factory, _ := newTestManager(t)
	ctx := context.Background()
	snap := createClaude(t, m)
	parentRt := newFakeRuntime("n1")
	childRt := newFakeRuntime("thr_abc123")
	factory.runtimes = []*fakeRuntime{parentRt, childRt}
	if err := m.SendMessage(ctx, snap.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	parentRt.events <- domain.Event{
		SessionID: snap.ID,
		Type:      domain.EventSubagentSpawned,
		Subagent:  &domain.SubagentSpawn{ThreadID: "thr_abc123", Title: "triage"},
	}
	var childID domain.SessionID
	eventually(t, "child session", func() bool {
		sessions, _ := repo.List(ctx)
		for _, s := range sessions {
			if s.ParentID == snap.ID && s.NativeID == "thr_abc123" {
				childID = s.ID
				return true
			}
		}
		return false
	})
	if !domain.IsWordSubagentName(string(childID)) {
		t.Fatalf("spawned subagent SessionID = %q, want word-based name", childID)
	}
}

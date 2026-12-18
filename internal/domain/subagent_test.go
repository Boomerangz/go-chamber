package domain

import (
	"errors"
	"testing"
)

func TestSubagentDepthAllows(t *testing.T) {
	cases := []struct {
		name string
		conv Conversation
		want bool
	}{
		{"root depth 0", Conversation{ID: "r", Parent: "", Depth: 0}, true},
		{"child depth 1", Conversation{ID: "c", Parent: "r", Depth: 1}, true},
		{"grandchild depth 2 at limit", Conversation{ID: "g", Parent: "c", Depth: 2}, false},
		{"depth 3 exceeds limit", Conversation{ID: "x", Parent: "g", Depth: 3}, false},
		{"corrupt parent without depth", Conversation{ID: "c", Parent: "r", Depth: 0}, false},
		{"corrupt depth without parent", Conversation{ID: "c", Parent: "", Depth: 1}, false},
		{"negative depth", Conversation{ID: "c", Parent: "r", Depth: -1}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SubagentDepthAllows(tc.conv); got != tc.want {
				t.Fatalf("SubagentDepthAllows(%+v) = %v, want %v", tc.conv, got, tc.want)
			}
		})
	}
}

func TestResolveParentChainRoot(t *testing.T) {
	parents := map[string]string{
		"root":  "",
		"child": "root",
		"grand": "child",
		"cycA":  "cycB",
		"cycB":  "cycA",
		"dng":   "missing",
	}
	load := func(id string) (string, bool, error) {
		p, ok := parents[id]
		return p, ok, nil
	}
	for id, want := range map[string]string{"root": "root", "child": "root", "grand": "root"} {
		got, err := ResolveParentChainRoot(id, load, 16)
		if err != nil || got != want {
			t.Fatalf("ResolveParentChainRoot(%q) = (%q, %v), want (%q, nil)", id, got, err, want)
		}
	}
	if _, err := ResolveParentChainRoot("cycA", load, 16); !errors.Is(err, ErrSubagentCycle) {
		t.Fatalf("cycle err = %v, want ErrSubagentCycle", err)
	}
	if _, err := ResolveParentChainRoot("dng", load, 16); !errors.Is(err, ErrSubagentMissingParent) {
		t.Fatalf("dangling err = %v, want ErrSubagentMissingParent", err)
	}
	if _, err := ResolveParentChainRoot("grand", load, 1); !errors.Is(err, ErrSubagentCycle) {
		t.Fatalf("step limit err = %v, want ErrSubagentCycle", err)
	}
	if _, err := ResolveParentChainRoot("", load, 8); !errors.Is(err, ErrSubagentMissingParent) {
		t.Fatalf("empty id err = %v, want ErrSubagentMissingParent", err)
	}
	boom := errors.New("boom")
	if _, err := ResolveParentChainRoot("root", func(string) (string, bool, error) { return "", false, boom }, 8); !errors.Is(err, boom) {
		t.Fatalf("propagated err = %v, want boom", err)
	}
}

func TestSubagentWordListsAndFormatting(t *testing.T) {
	adjs, nouns := SubagentWordCounts()
	if adjs < 64 || nouns < 64 {
		t.Fatalf("word list too small: adjs=%d nouns=%d", adjs, nouns)
	}
	seenAdj := make(map[string]bool, adjs)
	seenNoun := make(map[string]bool, nouns)
	for i := range adjs {
		name := SubagentNameAt(i, 0)
		if !IsWordSubagentName(name) {
			t.Fatalf("SubagentNameAt(%d, 0) = %q, not a valid word subagent name", i, name)
		}
		adj := name[:len(name)-len(SubagentNameAt(0, 0))+len(subagentAdjectives[0])]
		if seenAdj[adj] {
			t.Fatalf("duplicate adjective %q", adj)
		}
		seenAdj[adj] = true
	}
	for j := range nouns {
		name := SubagentNameAt(0, j)
		if !IsWordSubagentName(name) {
			t.Fatalf("SubagentNameAt(0, %d) = %q, not a valid word subagent name", j, name)
		}
		noun := subagentNouns[j]
		if seenNoun[noun] {
			t.Fatalf("duplicate noun %q", noun)
		}
		if seenAdj[noun] {
			t.Fatalf("word %q appears in both adjectives and nouns", noun)
		}
		seenNoun[noun] = true
	}

	triple := SubagentTripleNameAt(5, 5, 3)
	if !IsWordSubagentName(triple) {
		t.Fatalf("SubagentTripleNameAt(5, 5, 3) = %q, invalid", triple)
	}
	// Identical adjective indices must pick distinct adjectives.
	if triple == subagentAdjectives[5]+"-"+subagentAdjectives[5]+"-"+subagentNouns[3] {
		t.Fatalf("triple repeated adjective: %q", triple)
	}
	if neg := SubagentNameAt(-1, -2); !IsWordSubagentName(neg) {
		t.Fatalf("SubagentNameAt(-1, -2) = %q, invalid", neg)
	}
}

func TestIsWordSubagentName(t *testing.T) {
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"amber-falcon", true},
		{"bright-cedar-otter", true},
		{"amber-falcon-ridge-owl", true},
		{"", false},
		{"amber", false},
		{"Amber-Falcon", false},
		{"amber-falcon-2", false},
		{"amber_falcon", false},
		{"-amber-falcon", false},
		{"amber-falcon-", false},
		{"amber--falcon", false},
		{"K7X4M2P9Q3R8S5T6V7W2X3Y4Z5", false},
		{"a1b2c3d4e5f60708901234567890abcd", false},
	} {
		if got := IsWordSubagentName(tc.id); got != tc.want {
			t.Errorf("IsWordSubagentName(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}
